package gofirst

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func TestPhase4OwnershipImmediateAndSavedRoutes(t *testing.T) {
	for _, route := range []string{"reply", "token"} {
		for _, timing := range []string{"immediate", "saved"} {
			t.Run(route+"/"+timing, func(t *testing.T) {
				calls := make(chan error, 1)
				saved := make(chan IncomingRequest, 1)
				var r *phase4OwnershipRig
				send := func(req IncomingRequest) error {
					if route == "reply" {
						return req.Reply([]byte("result"), StatusOK)
					}
					return r.server.SendResponse(req.ResponseToken(), []byte("result"), StatusOK)
				}
				r = phase4OwnershipNew(t, Handlers{OnRequest: func(req IncomingRequest) {
					if timing == "immediate" {
						calls <- send(req)
					} else {
						saved <- req
					}
				}})
				peer, _ := r.peer(t, "routes")
				phase4OwnershipInput(t, peer, 41, []byte("work"))
				if timing == "saved" {
					req := phase2Receive(t, saved)
					phase4OwnershipIdle(t, r)
					calls <- send(req)
				}
				if err := phase2Receive(t, calls); err != nil {
					t.Fatal(err)
				}
				frame := phase3InboundFrame(t, peer)
				if frame.Header.Sequence != 41 || frame.Header.Status != wire.StatusOK || string(frame.Body) != "result" {
					t.Fatalf("response: %+v %q", frame.Header, frame.Body)
				}
				phase4OwnershipIdle(t, r)
			})
		}
	}
}

func TestPhase4OwnershipSavedRepliesAndRepeatedSequence(t *testing.T) {
	r := phase4OwnershipNew(t, Handlers{})
	peer, conn := r.peer(t, "same")
	phase4OwnershipInput(t, peer, 7, []byte("old"))
	old := phase2Receive(t, r.incoming)
	phase4OwnershipIdle(t, r)
	phase4OwnershipInput(t, peer, 7, []byte("new"))
	newer := phase2Receive(t, r.incoming)
	phase4OwnershipIdle(t, r)
	other := phase4OwnershipNew(t, Handlers{})
	if err := other.server.SendResponse(old.ResponseToken(), nil, StatusOK); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("wrong owner: %v", err)
	}
	for _, route := range []string{"reply", "token"} {
		var err error
		if route == "reply" {
			err = old.Reply([]byte(route), StatusOK)
		} else {
			err = r.server.SendResponse(old.ResponseToken(), []byte(route), StatusOK)
		}
		if err != nil {
			t.Fatalf("old %s invalidated by repeated sequence: %v", route, err)
		}
		f := phase3InboundFrame(t, peer)
		if f.Header.Sequence != 7 || string(f.Body) != route {
			t.Fatalf("old %s response: %+v %q", route, f.Header, f.Body)
		}
	}
	// No automatic duplicate prevention is promised: the application deliberately
	// discards newer rather than sending a third response for sequence seven.
	conn.Close()
	phase2AwaitRegistry(t, r.server.owner.owner, func() bool { return r.server.owner.owner.active == 0 })
	replacement, current := r.peer(t, "same")
	if current.Info().ID == conn.Info().ID {
		t.Fatal("replacement reused generation")
	}
	if err := old.Reply(nil, StatusOK); !errors.Is(err, ErrClosed) {
		t.Fatalf("old Reply after close: %v", err)
	}
	if err := r.server.SendResponse(newer.ResponseToken(), nil, StatusOK); !errors.Is(err, ErrClosed) {
		t.Fatalf("old Token after close: %v", err)
	}
	if current.Stats().OutboundQueueFrames != 0 {
		t.Fatal("old response rerouted to replacement")
	}
	phase4OwnershipInput(t, replacement, 8, nil)
	fresh := phase2Receive(t, r.incoming)
	if err := fresh.Reply([]byte("fresh"), StatusOK); err != nil {
		t.Fatal(err)
	}
	f := phase3InboundFrame(t, replacement)
	if f.Header.Sequence != 8 || string(f.Body) != "fresh" {
		t.Fatalf("replacement response: %+v %q", f.Header, f.Body)
	}
	phase4OwnershipIdle(t, r)
}

func TestPhase4OwnershipSavedHandlesDoNotRetainClosedEntryOrPayload(t *testing.T) {
	for _, route := range []string{"reply", "token"} {
		t.Run(route, func(t *testing.T) {
			payloadFreed, entryFreed := make(chan struct{}, 1), make(chan struct{}, 1)
			savedReply := make(chan func([]byte, Status) error, 1)
			savedToken := make(chan ResponseToken, 1)
			r := phase4OwnershipNew(t, Handlers{OnRequest: func(req IncomingRequest) {
				runtime.SetFinalizer(&req.Payload[0], func(*byte) { payloadFreed <- struct{}{} })
				if route == "reply" {
					savedReply <- req.Reply
				} else {
					savedToken <- req.ResponseToken()
				}
			}})
			peer, conn := r.peer(t, "collectible")
			func() {
				conn.conn.handle.mu.Lock()
				entry := conn.conn.handle.entry
				conn.conn.handle.mu.Unlock()
				runtime.SetFinalizer(entry, func(*bindEntry) { entryFreed <- struct{}{} })
			}()
			phase4OwnershipInput(t, peer, 1, bytes.Repeat([]byte{0x71}, 256*1024))
			var reply func([]byte, Status) error
			var token ResponseToken
			if route == "reply" {
				reply = phase2Receive(t, savedReply)
			} else {
				token = phase2Receive(t, savedToken)
			}
			phase4OwnershipIdle(t, r)
			conn.Close()
			r.server.owner.shutdown()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.server.WaitCallbacks(ctx); err != nil {
				t.Fatal(err)
			}
			deadline := time.NewTimer(5 * time.Second)
			defer deadline.Stop()
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			entryDone, payloadDone := false, false
			for !entryDone || !payloadDone {
				runtime.GC()
				select {
				case <-entryFreed:
					entryDone = true
				case <-payloadFreed:
					payloadDone = true
				case <-tick.C:
				case <-deadline.C:
					t.Fatalf("retained %s: entry finalized=%v payload finalized=%v", route, entryDone, payloadDone)
				}
			}
			var err error
			if route == "reply" {
				err = reply(nil, StatusOK)
			} else {
				err = r.server.SendResponse(token, nil, StatusOK)
			}
			if !errors.Is(err, ErrClosed) {
				t.Fatalf("saved handle after GC: %v", err)
			}
			runtime.KeepAlive(reply)
			runtime.KeepAlive(token)
		})
	}
}

func TestPhase4OwnershipInboundSequenceHistoryBounded(t *testing.T) {
	r := phase4OwnershipNew(t, Handlers{OnRequest: func(req IncomingRequest) { _ = req.Reply(req.Payload, StatusOK) }})
	peer, conn := r.peer(t, "history")
	for i := uint32(1); i <= 256; i++ {
		phase4OwnershipInput(t, peer, i, []byte{byte(i)})
		f := phase3InboundFrame(t, peer)
		if f.Header.Sequence != i {
			t.Fatalf("sequence=%d want %d", f.Header.Sequence, i)
		}
	}
	phase4OwnershipIdle(t, r)
	e, err := selectedEntry(conn.conn, false)
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.messages.pending) != 0 || len(e.messages.inbound) != 0 || e.messages.opportunities != 0 {
		t.Fatalf("retained inbound history: %+v", e.messages)
	}
}

func TestPhase4OwnershipFiveInputCopies(t *testing.T) {
	for _, operation := range []string{"Request", "RequestAsync", "SendOneWay", "Reply", "SendResponse"} {
		t.Run(operation, func(t *testing.T) {
			original := []byte("input payload remains immutable on wire")
			payload := append([]byte(nil), original...)
			if operation == "Reply" || operation == "SendResponse" {
				r := phase4OwnershipNew(t, Handlers{})
				peer, conn := r.peer(t, "copies")
				phase4OwnershipInput(t, peer, 91, nil)
				req := phase2Receive(t, r.incoming)
				phase4OwnershipIdle(t, r)
				var err error
				if operation == "Reply" {
					err = req.Reply(payload, StatusOK)
				} else {
					err = r.server.SendResponse(req.ResponseToken(), payload, StatusOK)
				}
				if err != nil {
					t.Fatal(err)
				}
				for i := range payload {
					payload[i] = 0xff
				}
				for _, s := range []Stats{r.server.Stats(), conn.Stats()} {
					if s.ApplicationBytes != int64(wire.HeaderSize+len(original)) {
						t.Fatalf("copy credit: %+v", s)
					}
				}
				frame := phase3InboundFrame(t, peer)
				if !bytes.Equal(frame.Body, original) {
					t.Fatalf("borrowed %s input: %q", operation, frame.Body)
				}
				phase4OwnershipIdle(t, r)
				return
			}
			h := phase3NewWriteHarness(t, SessionConfig{})
			entered, release := phase4OwnershipOnce()
			unblockWait, unblock := phase4OwnershipOnce()
			defer unblock()
			conn, _, peer := h.connect(t, func(c net.Conn, p []byte) (int, error) { release(); <-unblockWait; return c.Write(p) })
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan error, 1)
			switch operation {
			case "Request":
				go func() { _, err := h.client.Request(ctx, payload, WithMaxResponseBytes(16)); result <- err }()
			case "RequestAsync":
				if err := h.client.RequestAsync(ctx, payload, func(_ Response, err error) { result <- err }, WithMaxResponseBytes(16)); err != nil {
					t.Fatal(err)
				}
			case "SendOneWay":
				if err := h.client.SendOneWay(payload); err != nil {
					t.Fatal(err)
				}
			}
			phase2Receive(t, entered)
			if operation == "Request" || operation == "RequestAsync" {
				cancel()
				phase3AssertRequestError(t, phase2Receive(t, result), context.Canceled, Unknown)
			}
			// Sync has returned following cancellation, while the writer still owns
			// the entire copied frame. Async and one-way already returned on admission.
			for i := range payload {
				payload[i] = 0xee
			}
			for _, s := range []Stats{h.client.Stats(), conn.Stats()} {
				if s.ApplicationBytes != int64(wire.HeaderSize+len(original)) {
					t.Fatalf("in-flight copy credit: %+v", s)
				}
			}
			unblock()
			frame := phase3InboundFrame(t, peer)
			if !bytes.Equal(frame.Body, original) {
				t.Fatalf("borrowed %s input: %q", operation, frame.Body)
			}
			phase3WaitWriteConsumers(t, h)
			phase3InboundAwait(t, h.client.owner.connector.owner, h.client.Stats, func(s Stats) bool { return s.ApplicationBytes == 0 })
		})
	}
}

func TestPhase4OwnershipLocalRejectionDoesNotRetainInput(t *testing.T) {
	for _, operation := range []string{"Request", "RequestAsync", "SendOneWay", "Reply", "SendResponse"} {
		t.Run(operation, func(t *testing.T) {
			r := phase4OwnershipNew(t, Handlers{})
			peer, conn := r.peer(t, "rejected")
			phase4OwnershipInput(t, peer, 1, nil)
			req := phase2Receive(t, r.incoming)
			phase4OwnershipIdle(t, r)
			freed := make(chan struct{}, 1)
			var callbacks atomic.Int32
			func() {
				payload := make([]byte, wire.MaxBodySize+1)
				runtime.SetFinalizer(&payload[0], func(*byte) { freed <- struct{}{} })
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				var err error
				switch operation {
				case "Request":
					_, err = conn.Request(ctx, payload)
				case "RequestAsync":
					err = conn.RequestAsync(ctx, payload, func(Response, error) { callbacks.Add(1) })
				case "SendOneWay":
					err = conn.SendOneWay(payload)
				case "Reply":
					err = req.Reply(payload, StatusBusy)
				case "SendResponse":
					err = r.server.SendResponse(req.ResponseToken(), payload, StatusBusy)
				}
				if err == nil {
					t.Fatal("local rejection unexpectedly admitted")
				}
				for i := range payload {
					payload[i] = 0xfe
				}
			}()
			timeout := time.NewTimer(5 * time.Second)
			defer timeout.Stop()
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
		collected:
			for {
				runtime.GC()
				select {
				case <-freed:
					break collected
				case <-tick.C:
				case <-timeout.C:
					t.Fatal("rejected input retained")
				}
			}
			phase4OwnershipIdle(t, r)
			phase3AssertNoCredits(t, conn.Stats())
			if callbacks.Load() != 0 {
				t.Fatal("direct rejection invoked completion")
			}
		})
	}
}

func TestPhase4OwnershipCallbackCreditsEndWithLibraryUse(t *testing.T) {
	for _, mode := range []string{"incoming", "async"} {
		t.Run(mode, func(t *testing.T) {
			entered := make(chan []byte, 1)
			release, unblock := phase4OwnershipOnce()
			defer unblock()
			handlers := Handlers{}
			if mode == "incoming" {
				handlers.OnRequest = func(req IncomingRequest) { entered <- req.Payload; <-release }
			}
			r := phase4OwnershipNew(t, handlers)
			peer, conn := r.peer(t, "hold")
			payload := []byte("owned after callback")
			if mode == "incoming" {
				phase4OwnershipInput(t, peer, 1, payload)
			} else {
				if err := conn.RequestAsync(context.Background(), nil, func(resp Response, err error) {
					if err != nil {
						entered <- nil
						return
					}
					entered <- resp.Payload
					<-release
				}); err != nil {
					t.Fatal(err)
				}
				frame := phase3InboundFrame(t, peer)
				phase4OwnershipResponse(t, peer, frame.Header.Sequence, payload)
			}
			retained := phase2Receive(t, entered)
			if !bytes.Equal(retained, payload) {
				t.Fatalf("received payload=%q", retained)
			}
			for _, stats := range []Stats{r.server.Stats(), conn.Stats()} {
				if mode == "incoming" {
					if stats.ApplicationBytes != int64(wire.HeaderSize+len(payload)) {
						t.Fatalf("running application credit: %+v", stats)
					}
				} else if stats.ResponseBytes != int64(wire.HeaderSize+len(payload)) || stats.AsyncSlots != 1 || stats.Pending != 0 {
					t.Fatalf("running completion credit: %+v", stats)
				}
			}
			unblock()
			phase4OwnershipIdle(t, r)
			if !bytes.Equal(retained, payload) {
				t.Fatal("callback exit invalidated retained payload")
			}
		})
	}
}

func TestPhase4OwnershipReceivedPayloadCanOutliveConnection(t *testing.T) {
	for _, mode := range []string{"incoming", "sync", "async"} {
		t.Run(mode, func(t *testing.T) {
			r := phase4OwnershipNew(t, Handlers{})
			peer, conn := r.peer(t, "retain")
			expected := bytes.Repeat([]byte("retained without copy or Release"), 257)
			var retained []byte
			if mode == "incoming" {
				phase4OwnershipInput(t, peer, 101, expected)
				req := phase2Receive(t, r.incoming)
				retained = req.Payload
			} else {
				responses := make(chan Response, 1)
				failures := make(chan error, 1)
				done := func(response Response, err error) { responses <- response; failures <- err }
				if mode == "sync" {
					go func() { response, err := conn.Request(context.Background(), nil); done(response, err) }()
				} else if err := conn.RequestAsync(context.Background(), nil, done); err != nil {
					t.Fatal(err)
				}
				frame := phase3InboundFrame(t, peer)
				phase4OwnershipResponse(t, peer, frame.Header.Sequence, expected)
				retained = phase2Receive(t, responses).Payload
				if err := phase2Receive(t, failures); err != nil {
					t.Fatal(err)
				}
			}
			phase4OwnershipIdle(t, r)
			for i := uint32(200); i < 216; i++ {
				phase4OwnershipInput(t, peer, i, bytes.Repeat([]byte{byte(i)}, len(expected)))
				phase2Receive(t, r.incoming)
			}
			phase4OwnershipIdle(t, r)
			conn.Close()
			r.server.owner.shutdown()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.server.WaitCallbacks(ctx); err != nil {
				t.Fatal(err)
			}
			runtime.GC()
			if !bytes.Equal(retained, expected) {
				t.Fatal("retained application-owned payload changed")
			}
			phase3AssertNoCredits(t, r.server.Stats())
		})
	}
}

func TestPhase4OwnershipApplicationPanicCleanup(t *testing.T) {
	for _, group := range []string{"application", "completion", "lifecycle"} {
		t.Run(group, func(t *testing.T) {
			recovered := make(chan any, 1)
			var calls atomic.Int32
			panicCallback := func() { defer func() { recovered <- recover() }(); calls.Add(1); panic("application-owned panic") }
			handlers := Handlers{}
			if group == "application" {
				handlers.OnRequest = func(req IncomingRequest) {
					if err := req.Reply([]byte("once"), StatusOK); err != nil {
						recovered <- err
						return
					}
					panicCallback()
				}
			}
			if group == "lifecycle" {
				handlers.OnClose = func(ConnectionInfo, error) { panicCallback() }
			}
			r := phase4OwnershipNew(t, handlers)
			peer, conn := r.peer(t, "panic")
			switch group {
			case "application":
				phase4OwnershipInput(t, peer, 1, []byte("charged"))
				if frame := phase3InboundFrame(t, peer); string(frame.Body) != "once" {
					t.Fatalf("response before panic: %q", frame.Body)
				}
			case "completion":
				if err := conn.RequestAsync(context.Background(), []byte("charged"), func(Response, error) { panicCallback() }); err != nil {
					t.Fatal(err)
				}
				frame := phase3InboundFrame(t, peer)
				phase4OwnershipResponse(t, peer, frame.Header.Sequence, []byte("response credit"))
			case "lifecycle":
				conn.Close()
			}
			if got := phase2Receive(t, recovered); got != "application-owned panic" {
				t.Fatalf("panic delivered to application recovery: %v", got)
			}
			phase4OwnershipIdle(t, r)
			r.server.owner.shutdown()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.server.WaitCallbacks(ctx); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 1 {
				t.Fatalf("callback repeated %d times", calls.Load())
			}
			phase3AssertNoCredits(t, r.server.Stats())
		})
	}
}

func TestPhase4OwnershipUnrecoveredApplicationPanicsEscape(t *testing.T) {
	if group := os.Getenv("NETA_PHASE4_OWNERSHIP_PANIC"); group != "" {
		panicCallback := func() { panic("phase4 ownership unrecovered " + group) }
		handlers := Handlers{}
		if group == "application" {
			handlers.OnRequest = func(IncomingRequest) { panicCallback() }
		}
		if group == "lifecycle" {
			handlers.OnClose = func(ConnectionInfo, error) { panicCallback() }
		}
		r := phase4OwnershipNew(t, handlers)
		peer, conn := r.peer(t, "child")
		switch group {
		case "application":
			phase4OwnershipInput(t, peer, 1, nil)
		case "completion":
			if err := conn.RequestAsync(context.Background(), nil, func(Response, error) { panicCallback() }); err != nil {
				t.Fatal(err)
			}
			frame := phase3InboundFrame(t, peer)
			phase4OwnershipResponse(t, peer, frame.Header.Sequence, nil)
		case "lifecycle":
			conn.Close()
		}
		select {}
	}
	for _, group := range []string{"application", "completion", "lifecycle"} {
		t.Run(group, func(t *testing.T) {
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, "-test.run=^TestPhase4OwnershipUnrecoveredApplicationPanicsEscape$")
			cmd.Env = append(os.Environ(), "NETA_PHASE4_OWNERSHIP_PANIC="+group)
			output, err := cmd.CombinedOutput()
			if err == nil || ctx.Err() != nil || !strings.Contains(string(output), "panic: phase4 ownership unrecovered "+group) {
				t.Fatalf("%s panic swallowed: err=%v output=%s", group, err, output)
			}
		})
	}
}

func TestPhase4OwnershipDelayedResponseDuringStop(t *testing.T) {
	for _, route := range []string{"reply", "token"} {
		t.Run(route, func(t *testing.T) {
			r := phase4OwnershipNew(t, Handlers{})
			peer, conn := r.peer(t, "stop")
			phase4OwnershipInput(t, peer, 1, []byte("delayed"))
			req := phase2Receive(t, r.incoming)
			phase4OwnershipIdle(t, r)
			entry, err := selectedEntry(conn.conn, false)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			stopped := make(chan error, 1)
			go func() { stopped <- r.server.Stop(ctx) }()
			registry := r.server.owner.owner
			for {
				registry.mu.Lock()
				changed := registry.changeLocked()
				registry.mu.Unlock()
				entry.mu.Lock()
				draining := entry.messages.draining
				entry.mu.Unlock()
				if draining {
					break
				}
				select {
				case <-changed:
				case <-ctx.Done():
					t.Fatal("Stop did not enter draining")
				}
			}
			if route == "reply" {
				err = req.Reply([]byte("allowed"), StatusOK)
			} else {
				err = r.server.SendResponse(req.ResponseToken(), []byte("allowed"), StatusOK)
			}
			if err != nil {
				t.Fatalf("delayed response within grace: %v", err)
			}
			frame := phase3InboundFrame(t, peer)
			if frame.Header.Command != wire.CommandStreamResponse || string(frame.Body) != "allowed" {
				t.Fatalf("delayed response: %+v %q", frame.Header, frame.Body)
			}
			unbind := phase3InboundFrame(t, peer)
			if unbind.Header.Command != wire.CommandUnbindRequest {
				t.Fatalf("after response: %+v", unbind.Header)
			}
			reply, err := wire.EncodeUnbindResponse(unbind.Header.Sequence)
			if err != nil {
				t.Fatal(err)
			}
			phase3InboundWrite(t, peer, reply)
			if err := phase2Receive(t, stopped); err != nil {
				t.Fatal(err)
			}
			if err := req.Reply(nil, StatusOK); !errors.Is(err, ErrClosed) {
				t.Fatalf("post-Stop Reply: %v", err)
			}
			if err := r.server.SendResponse(req.ResponseToken(), nil, StatusOK); !errors.Is(err, ErrClosed) {
				t.Fatalf("post-Stop token: %v", err)
			}
		})
	}
}
