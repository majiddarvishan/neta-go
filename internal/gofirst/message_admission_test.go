package gofirst

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func TestWriterRechecksQueuedRequest(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded, ErrRequestTimeout} {
			t.Run(fmt.Sprintf("async=%t/%v", async, cause), func(t *testing.T) {
				// Start only the writer, after expiry, so the timer and AfterFunc cannot win first.
				r := wakeTestRegistry(t)
				if cause == ErrRequestTimeout {
					r.messages.settings.session.RequestTimeout = phase2Duration(time.Nanosecond)
				}
				socket, peer := net.Pipe()
				defer peer.Close()
				defer r.stop()
				e, err := r.begin(context.Background(), socket, 5*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				conn := Connection{phase2Publish(t, e, "queued")}
				rig := phase4OptionsRig{conn: conn}
				ctx := phase5Deadline(10)
				call := rig.start(t, ctx, async)
				phase2AwaitRegistry(t, r, func() bool { return r.messages.used.Pending == 1 })
				if cause != ErrRequestTimeout {
					if !e.messages.deadlines[0].stopCancel() {
						t.Fatal("cancellation already ran")
					}
					ctx.finish(cause)
				}
				if err := conn.SendOneWay([]byte("fresh")); err != nil {
					t.Fatal(err)
				}
				r.mu.Lock()
				r.writers++
				r.mu.Unlock()
				go e.writeMessages(socket)
				if f := phase3ReadWriteFrame(t, peer); string(f.Body) != "fresh" {
					t.Fatalf("sent expired request: %q", f.Body)
				}
				phase3AssertRequestError(t, phase4OptionsGet(t, call).err, cause, NotSent)
				phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 && r.messages.used.AsyncSlots == 0 })
				for _, s := range []Stats{ownerStats(r), conn.Stats()} {
					phase3AssertNoCredits(t, s)
					if (cause == ErrRequestTimeout && s.RequestTimeouts != 1) || (cause != ErrRequestTimeout && s.RequestTimeouts != 0) {
						t.Fatalf("timeout count: %d", s.RequestTimeouts)
					}
				}
			})
		}
	}
}

func TestUnusedResponseCreditWhileCallbackBlocked(t *testing.T) {
	for _, reading := range []bool{false, true} {
		t.Run(fmt.Sprintf("reading=%t", reading), func(t *testing.T) {
			const budget = 4096 + wire.HeaderSize
			r := phase4OptionsNew(t, "Client", ProtocolV2, SessionConfig{ResponseBytes: budget}, OwnerLimits{ResponseBytes: budget})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			entered := make(chan error, 1)
			gate, release := phase4ConcurrencyGate(t)
			opt := WithMaxResponseBytes(4096)
			_, err := r.request(ctx, true, func(_ Response, err error) { entered <- err; <-gate }, opt)
			if err != nil {
				t.Fatal(err)
			}
			f := r.frame(t)
			body, err := wire.EncodeStreamResponse(f.Header.Sequence, wire.StatusOK, []byte("abc"))
			if err != nil {
				t.Fatal(err)
			}
			if reading {
				phase3InboundWrite(t, r.peer, body[:wire.HeaderSize])
				phase3InboundWrite(t, r.peer, body[wire.HeaderSize:wire.HeaderSize+1])
			}
			cancel()
			phase3AssertRequestError(t, phase2Receive(t, entered), context.Canceled, Unknown)
			if reading {
				r.credits(t, int64(len(body)), 0)
				phase3InboundWrite(t, r.peer, body[wire.HeaderSize+1:])
				phase3InboundControl(t, &phase3InboundPeer{raw: r.peer}, 707)
			}
			r.credits(t, 0, 0)
			for _, s := range []Stats{r.stats(), r.conn.Stats()} {
				if s.AsyncSlots != 1 {
					t.Fatalf("delivery slot released early: %+v", s)
				}
			}
			next := r.start(t, context.Background(), false, opt)
			r.reply(t, r.frame(t).Header.Sequence, []byte("next"))
			if v := phase4OptionsGet(t, next); v.err != nil || string(v.response.Payload) != "next" {
				t.Fatal(v)
			}
			release()
			r.empty(t)
		})
	}
}

func TestReplyRejectedBeforeStopTeardown(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			t.Run(role+"/"+cause.Error(), func(t *testing.T) {
				r := phase5New(t, role, phase5Config{})
				peer, conn := r.open(t, "late")
				phase4OwnershipInput(t, peer, 1, nil)
				req := phase2Receive(t, r.incoming)
				phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.messages.used.ApplicationBytes == 0 })
				ctx := phase5Deadline(10)
				shutdown := make(chan struct{})
				gate, release := phase4ConcurrencyGate(t)
				done := make(chan error, 1)
				go func() {
					done <- stopMessageOwner(ctx, r.registry, func() {
						close(shutdown)
						<-gate
						r.shutdown()
					})
				}()
				phase5Draining(t, r, conn)
				ctx.finish(cause)
				phase2Receive(t, shutdown)
				if err := req.Reply(nil, StatusOK); !errors.Is(err, ErrStopping) {
					t.Errorf("late Reply: %v", err)
				}
				var err error
				if role == "client" {
					err = r.client.SendResponse(req.ResponseToken(), nil, StatusOK)
				} else {
					err = r.server.SendResponse(req.ResponseToken(), nil, StatusOK)
				}
				if !errors.Is(err, ErrStopping) || conn.Stats().ApplicationBytes != 0 {
					t.Errorf("late token: %v stats=%+v", err, conn.Stats())
				}
				release()
				phase5StopResult(t, done, cause)
			})
		}
	}
}

func TestLocalUnbindNeverStartsReconnect(t *testing.T) {
	for _, mode := range []string{"ack", "cancel", "timeout", "eof"} {
		t.Run(mode, func(t *testing.T) {
			clock := phase5NewClock()
			cfg := phase5Config{reconnect: ReconnectConfig{Enabled: true}, timing: clock.timing()}
			if mode == "timeout" {
				cfg.session.UnbindTimeout = phase2Duration(50 * time.Millisecond)
			}
			r := phase5New(t, "client", cfg)
			peer, conn := r.open(t, "local")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- conn.Unbind(ctx) }()
			f := phase3InboundFrame(t, peer)
			if f.Header.Command != wire.CommandUnbindRequest {
				t.Fatal(f.Header)
			}
			var want error
			switch mode {
			case "ack":
				phase5AckUnbind(t, peer, f.Header.Sequence)
			case "cancel":
				cancel()
				want = context.Canceled
			case "timeout":
				want = ErrRequestTimeout
			case "eof":
				// Reading from net.Pipe can finish before the writer clears its deadline.
				e := phase4ConcurrencyEntry(conn)
				phase5AwaitEntry(t, e, func() bool { return e.messages.controlBytes == 0 })
				peer.Close()
				want = io.EOF
			}
			phase5StopResult(t, done, want)
			r.registry.mu.Lock()
			recovering := r.registry.reconnects != 0 || r.registry.messages.reconnecting
			r.registry.mu.Unlock()
			if recovering || clock.waits.Load() != 0 || r.stats().ReconnectAttempts != 0 {
				t.Fatal("recovery scheduled after intentional Unbind")
			}
		})
	}
}
