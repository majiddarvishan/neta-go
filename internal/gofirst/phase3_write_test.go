package gofirst

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// The Bind exchange uses the real pipe. The script is armed only after Connect,
// so barriers below apply to the production message writer, not the handshake.
type phase3WriteConn struct {
	net.Conn
	write     func(net.Conn, []byte) (int, error)
	armed     atomic.Bool
	writes    atomic.Int32
	mu        sync.Mutex
	deadlines []time.Time
}

func (c *phase3WriteConn) Write(p []byte) (int, error) {
	if c.armed.Load() {
		c.writes.Add(1)
		if c.write != nil {
			return c.write(c.Conn, p)
		}
	}
	return c.Conn.Write(p)
}

func (c *phase3WriteConn) SetWriteDeadline(deadline time.Time) error {
	if c.armed.Load() {
		c.mu.Lock()
		c.deadlines = append(c.deadlines, deadline)
		c.mu.Unlock()
	}
	return c.Conn.SetWriteDeadline(deadline)
}

func (c *phase3WriteConn) writeDeadlines() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Time(nil), c.deadlines...)
}

type phase3WriteClose struct {
	info  ConnectionInfo
	cause error
}

type phase3WriteHarness struct {
	client *Client
	dials  chan net.Conn
	closes chan phase3WriteClose
	closed atomic.Int32
}

func phase3NewWriteHarness(t *testing.T, session SessionConfig) *phase3WriteHarness {
	t.Helper()
	idle := time.Duration(0)
	session.EnquireIdle = &idle
	h := &phase3WriteHarness{dials: make(chan net.Conn, 1), closes: make(chan phase3WriteClose, 8)}
	client, err := NewClient(ClientConfig{
		Address: "pipe:1", SystemID: "phase3-writer", Session: session,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			select {
			case socket := <-h.dials:
				return socket, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		Handlers: Handlers{
			OnRequest: func(IncomingRequest) {},
			OnClose: func(info ConnectionInfo, cause error) {
				h.closed.Add(1)
				h.closes <- phase3WriteClose{info, cause}
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.client = client
	t.Cleanup(func() {
		client.owner.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.WaitCallbacks(ctx); err != nil {
			t.Errorf("writer cleanup: %v", err)
		}
	})
	return h
}

func (h *phase3WriteHarness) connect(t *testing.T, script func(net.Conn, []byte) (int, error)) (Connection, *phase3WriteConn, net.Conn) {
	t.Helper()
	socket, peer := net.Pipe()
	writing := &phase3WriteConn{Conn: socket, write: script}
	t.Cleanup(func() { _ = peer.Close(); _ = socket.Close() })
	h.dials <- writing
	binding := make(chan error, 1)
	go func() { binding <- phase2AnswerClient(peer, version2, wire.BindBiDirectional) }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.client.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := phase2Receive(t, binding); err != nil {
		t.Fatal(err)
	}
	conn, ok := h.client.Connection()
	if !ok {
		t.Fatal("Connect did not publish the connection")
	}
	writing.armed.Store(true)
	return conn, writing, peer
}

type phase3WriteResult struct {
	result chan error
	calls  atomic.Int32
}

func phase3StartWriteRequest(t *testing.T, client *Client, async bool, ctx context.Context, payload []byte) *phase3WriteResult {
	t.Helper()
	result := &phase3WriteResult{result: make(chan error, 4)}
	done := func(_ Response, err error) { result.calls.Add(1); result.result <- err }
	if async {
		if err := client.RequestAsync(ctx, payload, done, WithMaxResponseBytes(16)); err != nil {
			t.Fatalf("RequestAsync admission: %v", err)
		}
	} else {
		go func() {
			response, err := client.Request(ctx, payload, WithMaxResponseBytes(16))
			done(response, err)
		}()
	}
	return result
}

func phase3AssertRequestError(t *testing.T, err, cause error, state SendState) {
	t.Helper()
	var request *RequestError
	if !errors.Is(err, cause) || !errors.As(err, &request) || request.SendState != state {
		t.Fatalf("result=%v; want cause=%v send state=%v", err, cause, state)
	}
}

func phase3AssertWriteCredits(t *testing.T, h *phase3WriteHarness, conn Connection, frames int, queuedBytes, applicationBytes int64) {
	t.Helper()
	for _, stats := range []Stats{h.client.Stats(), conn.Stats()} {
		if stats.Pending != 0 || stats.ResponseBytes != 0 || stats.AsyncSlots != 0 ||
			stats.OutboundQueueFrames != frames || stats.OutboundQueueBytes != queuedBytes || stats.ApplicationBytes != applicationBytes {
			t.Fatalf("unexpected writer credit: %+v; want queued=(%d,%d) application=%d", stats, frames, queuedBytes, applicationBytes)
		}
	}
}

func phase3WaitWriteConsumers(t *testing.T, h *phase3WriteHarness) {
	t.Helper()
	r := h.client.owner.connector.owner
	phase2AwaitRegistry(t, r, func() bool {
		s := r.messages.used
		return s.Pending == 0 && s.AsyncSlots == 0 && s.ResponseBytes == 0
	})
}

func phase3AssertSingleWriteResult(t *testing.T, result *phase3WriteResult) {
	t.Helper()
	if calls := result.calls.Load(); calls != 1 {
		t.Fatalf("result delivered %d times, want exactly one", calls)
	}
	select {
	case err := <-result.result:
		t.Fatalf("second result: %v", err)
	default:
	}
}

func phase3ReadWriteFrame(t *testing.T, peer net.Conn) wire.Frame {
	t.Helper()
	if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var headerBytes [wire.HeaderSize]byte
	if _, err := io.ReadFull(peer, headerBytes[:]); err != nil {
		t.Fatal(err)
	}
	header, err := wire.ParseHeader(headerBytes[:])
	if err != nil {
		t.Fatal(err)
	}
	body := make([]byte, int(header.Length)-wire.HeaderSize)
	if _, err := io.ReadFull(peer, body); err != nil {
		t.Fatal(err)
	}
	return wire.Frame{Header: header, Body: body}
}

// D-021: zero-byte errors are terminal too; once writer ownership starts the
// active request is Unknown, while the untouched queued request is NotSent.
func TestPhase3WriteFailureClosesAndSettlesOnce(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		for _, partial := range []bool{false, true} {
			for _, async := range []bool{false, true} {
				t.Run(fmt.Sprintf("timeout=%t/partial=%t/async=%t", timeout, partial, async), func(t *testing.T) {
					requestTimeout, writeTimeout := time.Minute, 300*time.Millisecond
					h := phase3NewWriteHarness(t, SessionConfig{RequestTimeout: &requestTimeout, WriteTimeout: &writeTimeout})
					entered, release := make(chan struct{}), make(chan struct{})
					unblock := sync.OnceFunc(func() { close(release) })
					t.Cleanup(unblock)
					injected := errors.New("phase3 injected write failure")
					conn, socket, peer := h.connect(t, func(raw net.Conn, p []byte) (int, error) {
						close(entered)
						<-release
						if timeout {
							return raw.Write(p)
						}
						if !partial {
							return 0, injected
						}
						n, err := raw.Write(p[:4])
						if err != nil {
							return n, err
						}
						return n, injected
					})
					active := phase3StartWriteRequest(t, h.client, async, context.Background(), []byte("writing"))
					phase2Receive(t, entered)
					queued := phase3StartWriteRequest(t, h.client, !async, context.Background(), []byte("queued"))
					r := h.client.owner.connector.owner
					phase2AwaitRegistry(t, r, func() bool { return r.messages.used.Pending == 2 && r.messages.used.OutboundQueueFrames == 1 })
					unblock()
					if partial {
						if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
							t.Fatal(err)
						}
						var prefix [4]byte
						if _, err := io.ReadFull(peer, prefix[:]); err != nil {
							t.Fatalf("partial frame was not written: %v", err)
						}
					}
					cause := injected
					if timeout {
						cause = ErrWriteTimeout
					}
					phase3AssertRequestError(t, phase2Receive(t, active.result), cause, Unknown)
					phase3AssertRequestError(t, phase2Receive(t, queued.result), cause, NotSent)
					event := phase2Receive(t, h.closes)
					if event.info.ID != conn.Info().ID || event.info.State != "closed" || !errors.Is(event.cause, cause) {
						t.Fatalf("wrong connection event: %+v", event)
					}
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					h.client.owner.shutdown()
					if err := h.client.WaitCallbacks(ctx); err != nil {
						t.Fatal(err)
					}
					if _, ok := h.client.Connection(); ok || conn.Info().State != "closed" || h.closed.Load() != 1 {
						t.Fatal("write error did not close exactly the failed connection")
					}
					if socket.writes.Load() != 1 {
						t.Fatalf("writer attempted a later frame after failure: writes=%d", socket.writes.Load())
					}
					var extra [1]byte
					if n, err := peer.Read(extra[:]); n != 0 || !errors.Is(err, io.EOF) {
						t.Fatalf("failed socket remained writable or emitted another frame: n=%d err=%v", n, err)
					}
					phase3AssertWriteCredits(t, h, conn, 0, 0, 0)
					phase3AssertSingleWriteResult(t, active)
					phase3AssertSingleWriteResult(t, queued)
				})
			}
		}
	}
}

func TestPhase3QueuedTimeIsNotFrameWriteTimeout(t *testing.T) {
	requestTimeout, writeTimeout := time.Minute, 600*time.Millisecond
	h := phase3NewWriteHarness(t, SessionConfig{RequestTimeout: &requestTimeout, WriteTimeout: &writeTimeout})
	entered := make(chan struct{}, 2)
	conn, socket, peer := h.connect(t, func(raw net.Conn, p []byte) (int, error) {
		entered <- struct{}{}
		return raw.Write(p)
	})
	if err := h.client.SendOneWay([]byte("first frame")); err != nil {
		t.Fatal(err)
	}
	phase2Receive(t, entered)
	firstDeadlines := socket.writeDeadlines()
	if len(firstDeadlines) != 1 || firstDeadlines[0].IsZero() {
		t.Fatalf("first writer deadline=%v", firstDeadlines)
	}
	firstDeadline := firstDeadlines[0]
	if err := h.client.SendOneWay([]byte("queued frame")); err != nil {
		t.Fatal(err)
	}
	phase3AssertWriteCredits(t, h, conn, 1, int64(wire.HeaderSize+len("queued frame")),
		int64(2*wire.HeaderSize+len("first frame")+len("queued frame")))
	// Keep the second frame queued for most of a complete WriteTimeout. Both
	// waits below model the actual socket deadline, not scheduling/idle guesses.
	queueTimer := time.NewTimer(time.Until(firstDeadline.Add(-writeTimeout / 3)))
	defer queueTimer.Stop()
	<-queueTimer.C
	writerReleased := time.Now()
	if first := phase3ReadWriteFrame(t, peer); string(first.Body) != "first frame" {
		t.Fatalf("unexpected first frame: %q", first.Body)
	}
	phase2Receive(t, entered)
	var frameDeadlines []time.Time
	for _, deadline := range socket.writeDeadlines() {
		if !deadline.IsZero() {
			frameDeadlines = append(frameDeadlines, deadline)
		}
	}
	if len(frameDeadlines) != 2 || frameDeadlines[1].Before(writerReleased.Add(writeTimeout)) {
		t.Fatalf("queued time consumed the second frame's timeout: release=%v deadlines=%v", writerReleased, frameDeadlines)
	}
	// Let the original frame's deadline (also approximately the queued
	// frame's admission+WriteTimeout) pass before reading the second frame.
	secondTimer := time.NewTimer(time.Until(firstDeadline.Add(writeTimeout / 6)))
	defer secondTimer.Stop()
	<-secondTimer.C
	if second := phase3ReadWriteFrame(t, peer); string(second.Body) != "queued frame" {
		t.Fatalf("unexpected queued frame: %q", second.Body)
	}
	r := h.client.owner.connector.owner
	phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 })
	if current, ok := h.client.Connection(); !ok || current.Info().ID != conn.Info().ID || h.closed.Load() != 0 {
		t.Fatal("queue residence incorrectly expired the later frame's write timeout")
	}
	phase3AssertWriteCredits(t, h, conn, 0, 0, 0)
}

func TestPhase3ProgressCannotExtendFrameWriteTimeout(t *testing.T) {
	requestTimeout, writeTimeout := time.Minute, 400*time.Millisecond
	h := phase3NewWriteHarness(t, SessionConfig{RequestTimeout: &requestTimeout, WriteTimeout: &writeTimeout})
	entered := make(chan struct{}, 1)
	conn, socket, peer := h.connect(t, func(raw net.Conn, p []byte) (int, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		return raw.Write(p[:1])
	})
	result := phase3StartWriteRequest(t, h.client, true, context.Background(), []byte("progress cannot renew the frame deadline"))
	phase2Receive(t, entered)
	deadlines := socket.writeDeadlines()
	if len(deadlines) != 1 || deadlines[0].IsZero() {
		t.Fatalf("missing frame deadline before first Write: %v", deadlines)
	}
	deadline := deadlines[0]
	if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var progress [1]byte
	if _, err := io.ReadFull(peer, progress[:]); err != nil {
		t.Fatal(err)
	}
	// This timer models actual network progress halfway through the frame's
	// timeout. Synchronization everywhere else uses channels/registry changes.
	timer := time.NewTimer(time.Until(deadline.Add(-writeTimeout / 2)))
	defer timer.Stop()
	<-timer.C
	if _, err := io.ReadFull(peer, progress[:]); err != nil {
		t.Fatalf("second positive write before the original deadline: %v", err)
	}
	phase3AssertRequestError(t, phase2Receive(t, result.result), ErrWriteTimeout, Unknown)
	if event := phase2Receive(t, h.closes); !errors.Is(event.cause, ErrWriteTimeout) {
		t.Fatalf("write timeout event=%v", event.cause)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h.client.owner.shutdown()
	if err := h.client.WaitCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	if socket.writes.Load() != 3 {
		t.Fatalf("want two successful partial writes and one timeout; writes=%d", socket.writes.Load())
	}
	for _, actual := range socket.writeDeadlines() {
		if !actual.IsZero() && !actual.Equal(deadline) {
			t.Fatalf("partial write extended absolute deadline: first=%v later=%v", deadline, actual)
		}
	}
	if conn.Info().State != "closed" || h.closed.Load() != 1 {
		t.Fatal("progressive write timeout did not close its connection exactly once")
	}
	phase3AssertWriteCredits(t, h, conn, 0, 0, 0)
	phase3AssertSingleWriteResult(t, result)
}

func TestPhase3RequestEndDoesNotCutCurrentWrite(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		for _, async := range []bool{false, true} {
			t.Run(fmt.Sprintf("timeout=%t/async=%t", timeout, async), func(t *testing.T) {
				requestTimeout, writeTimeout := time.Minute, time.Minute
				if timeout {
					requestTimeout = 150 * time.Millisecond
				}
				h := phase3NewWriteHarness(t, SessionConfig{RequestTimeout: &requestTimeout, WriteTimeout: &writeTimeout})
				entered, release := make(chan struct{}), make(chan struct{})
				unblock := sync.OnceFunc(func() { close(release) })
				t.Cleanup(unblock)
				var first atomic.Bool
				conn, _, peer := h.connect(t, func(raw net.Conn, p []byte) (int, error) {
					if first.CompareAndSwap(false, true) {
						close(entered)
						<-release
					}
					return raw.Write(p)
				})
				payload := []byte("independent copied writing frame")
				expected := bytes.Clone(payload)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				active := phase3StartWriteRequest(t, h.client, async, ctx, payload)
				phase2Receive(t, entered)
				if async {
					// Admission has returned, but completion is still pending.
					for i := range payload {
						payload[i] = 0xfe
					}
				}
				queuedCtx, cancelQueued := context.WithCancel(context.Background())
				defer cancelQueued()
				queued := phase3StartWriteRequest(t, h.client, !async, queuedCtx, []byte("must never be written"))
				r := h.client.owner.connector.owner
				phase2AwaitRegistry(t, r, func() bool { return r.messages.used.Pending == 2 && r.messages.used.OutboundQueueFrames == 1 })
				cancelQueued()
				phase3AssertRequestError(t, phase2Receive(t, queued.result), context.Canceled, NotSent)
				cause := error(ErrRequestTimeout)
				if !timeout {
					cancel()
					cause = context.Canceled
				}
				phase3AssertRequestError(t, phase2Receive(t, active.result), cause, Unknown)
				phase3WaitWriteConsumers(t, h)
				phase3AssertWriteCredits(t, h, conn, 0, 0, int64(wire.HeaderSize+len(expected)))
				if current, ok := h.client.Connection(); !ok || current.Info().ID != conn.Info().ID || conn.Info().State != "bound" || h.closed.Load() != 0 {
					t.Fatal("request cancellation/timeout cut the in-progress write")
				}
				for _, stats := range []Stats{h.client.Stats(), conn.Stats()} {
					wantTimeouts := uint64(0)
					if timeout {
						wantTimeouts = 1
					}
					if stats.RequestTimeouts != wantTimeouts {
						t.Fatalf("request deadline accounting: %+v", stats)
					}
				}
				// Sync has returned, and Async has both returned from admission and
				// delivered completion. Either permits immediate caller-buffer reuse.
				for i := range payload {
					payload[i] = 0xff
				}
				unblock()
				frame := phase3ReadWriteFrame(t, peer)
				if frame.Header.Command != wire.CommandStreamRequest || !bytes.Equal(frame.Body, expected) {
					t.Fatalf("request end truncated or changed copied frame: %+v", frame)
				}
				phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 })
				late, err := wire.EncodeStreamResponse(frame.Header.Sequence, wire.StatusOK, []byte("late"))
				if err != nil {
					t.Fatal(err)
				}
				if err := writeBind(peer, late); err != nil {
					t.Fatal(err)
				}
				phase2AwaitRegistry(t, r, func() bool { return r.messages.used.LateResponses == 1 })
				for _, stats := range []Stats{h.client.Stats(), conn.Stats()} {
					if stats.LateResponses != 1 {
						t.Fatalf("late response not recorded exactly once: %+v", stats)
					}
				}
				// A subsequent frame provides a wire-order barrier: a cancelled
				// queued frame, if mistakenly retained, would be observed here.
				fresh := phase3StartWriteRequest(t, h.client, true, context.Background(), []byte("fresh"))
				next := phase3ReadWriteFrame(t, peer)
				if string(next.Body) != "fresh" {
					t.Fatalf("cancelled queued frame escaped: %q", next.Body)
				}
				reply, err := wire.EncodeStreamResponse(next.Header.Sequence, wire.StatusOK, []byte("ok"))
				if err != nil {
					t.Fatal(err)
				}
				if err := writeBind(peer, reply); err != nil {
					t.Fatal(err)
				}
				if err := phase2Receive(t, fresh.result); err != nil {
					t.Fatalf("same connection did not recover: %v", err)
				}
				conn.Close()
				h.client.owner.shutdown()
				waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer waitCancel()
				if err := h.client.WaitCallbacks(waitCtx); err != nil {
					t.Fatal(err)
				}
				phase3AssertWriteCredits(t, h, conn, 0, 0, 0)
				phase3AssertSingleWriteResult(t, active)
				phase3AssertSingleWriteResult(t, queued)
				phase3AssertSingleWriteResult(t, fresh)
			})
		}
	}
}

func TestPhase3RequestTimeoutThenWriteFailureHasOneResult(t *testing.T) {
	for _, async := range []bool{false, true} {
		t.Run(fmt.Sprintf("async=%t", async), func(t *testing.T) {
			requestTimeout, writeTimeout := 20*time.Millisecond, 150*time.Millisecond
			h := phase3NewWriteHarness(t, SessionConfig{RequestTimeout: &requestTimeout, WriteTimeout: &writeTimeout})
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			t.Cleanup(unblock)
			conn, _, _ := h.connect(t, func(raw net.Conn, p []byte) (int, error) {
				close(entered)
				<-release
				return raw.Write(p)
			})
			payload := []byte("deadline before write failure")
			result := phase3StartWriteRequest(t, h.client, async, context.Background(), payload)
			phase2Receive(t, entered)
			phase3AssertRequestError(t, phase2Receive(t, result.result), ErrRequestTimeout, Unknown)
			phase3WaitWriteConsumers(t, h)
			phase3AssertWriteCredits(t, h, conn, 0, 0, int64(wire.HeaderSize+len(payload)))
			unblock()
			if event := phase2Receive(t, h.closes); !errors.Is(event.cause, ErrWriteTimeout) {
				t.Fatalf("late write failure: %v", event.cause)
			}
			h.client.owner.shutdown()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := h.client.WaitCallbacks(ctx); err != nil {
				t.Fatal(err)
			}
			phase3AssertWriteCredits(t, h, conn, 0, 0, 0)
			phase3AssertSingleWriteResult(t, result)
		})
	}
}

func TestPhase3OneWayAdmissionNoResponseTrackingOrReplay(t *testing.T) {
	requestTimeout, writeTimeout := 80*time.Millisecond, time.Minute
	h := phase3NewWriteHarness(t, SessionConfig{RequestTimeout: &requestTimeout, WriteTimeout: &writeTimeout})
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	injected := errors.New("phase3 late one-way write failure")
	conn, socket, _ := h.connect(t, func(net.Conn, []byte) (int, error) {
		close(entered)
		<-release
		return 0, injected
	})
	first, second := []byte("one-way writing"), []byte("one-way queued")
	admitted := make(chan error, 1)
	go func() { admitted <- h.client.SendOneWay(first) }()
	if err := phase2Receive(t, admitted); err != nil {
		t.Fatalf("local one-way admission: %v", err)
	}
	phase2Receive(t, entered)
	if err := h.client.SendOneWay(second); err != nil {
		t.Fatalf("queued one-way admission: %v", err)
	}
	firstBytes, secondBytes := int64(wire.HeaderSize+len(first)), int64(wire.HeaderSize+len(second))
	phase3AssertWriteCredits(t, h, conn, 1, secondBytes, firstBytes+secondBytes)
	// A real request deadline supplies a barrier after RequestTimeout has
	// elapsed. Neither one-way frame may acquire a request deadline of its own.
	probe := phase3StartWriteRequest(t, h.client, true, context.Background(), []byte("deadline probe"))
	phase3AssertRequestError(t, phase2Receive(t, probe.result), ErrRequestTimeout, NotSent)
	phase3WaitWriteConsumers(t, h)
	phase3AssertWriteCredits(t, h, conn, 1, secondBytes, firstBytes+secondBytes)
	for _, stats := range []Stats{h.client.Stats(), conn.Stats()} {
		if stats.RequestTimeouts != 1 {
			t.Fatalf("one-way acquired response/deadline obligations: %+v", stats)
		}
	}
	if h.closed.Load() != 0 {
		t.Fatal("request deadline closed a connection carrying only one-way frames")
	}
	unblock()
	if event := phase2Receive(t, h.closes); event.info.ID != conn.Info().ID || !errors.Is(event.cause, injected) {
		t.Fatalf("late one-way failure was not a connection-only event: %+v", event)
	}
	r := h.client.owner.connector.owner
	phase2AwaitRegistry(t, r, func() bool {
		return r.active == 0 && r.readers == 0 && r.writers == 0 && r.timers == 0 && r.closing == 0 &&
			r.closeUsed == 0 && r.lifecycleRunning == 0 && r.messages.completionRunning == 0 &&
			r.messages.used.AsyncSlots == 0 && r.messages.used.ResponseBytes == 0
	})
	if h.closed.Load() != 1 || socket.writes.Load() != 1 {
		t.Fatal("one-way failure retried a later frame or emitted multiple close events")
	}
	phase3AssertWriteCredits(t, h, conn, 0, 0, 0)
	phase3AssertSingleWriteResult(t, probe)
	fresh, _, peer := h.connect(t, nil)
	if fresh.Info().ID == conn.Info().ID {
		t.Fatal("replacement reused the old connection identity")
	}
	if err := h.client.SendOneWay([]byte("replacement only")); err != nil {
		t.Fatal(err)
	}
	frame := phase3ReadWriteFrame(t, peer)
	if frame.Header.Command != wire.CommandStreamRequest || string(frame.Body) != "replacement only" {
		t.Fatalf("old one-way frame replayed on replacement: %+v", frame)
	}
	phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 })
	phase3AssertWriteCredits(t, h, fresh, 0, 0, 0)
	fresh.Close()
	h.client.owner.shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.client.WaitCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	phase3AssertSingleWriteResult(t, probe)
}

func TestPhase3OneWayCopiesUntilWriteEnds(t *testing.T) {
	h := phase3NewWriteHarness(t, SessionConfig{})
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	conn, _, peer := h.connect(t, func(raw net.Conn, p []byte) (int, error) {
		close(entered)
		<-release
		return raw.Write(p)
	})
	payload := []byte("copy before one-way admission returns")
	expected := bytes.Clone(payload)
	if err := h.client.SendOneWay(payload); err != nil {
		t.Fatal(err)
	}
	phase2Receive(t, entered)
	for i := range payload {
		payload[i] = 0xff
	}
	phase3AssertWriteCredits(t, h, conn, 0, 0, int64(wire.HeaderSize+len(expected)))
	unblock()
	frame := phase3ReadWriteFrame(t, peer)
	if frame.Header.Command != wire.CommandStreamRequest || !bytes.Equal(frame.Body, expected) {
		t.Fatalf("caller reuse changed locally accepted one-way frame: %+v", frame)
	}
	r := h.client.owner.connector.owner
	phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 })
	phase3AssertWriteCredits(t, h, conn, 0, 0, 0)
}
