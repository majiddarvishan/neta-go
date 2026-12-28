package gofirst

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func phase5StopResult(t *testing.T, ch <-chan error, want error) {
	t.Helper()
	got := phase2Receive(t, ch)
	if !errors.Is(got, want) || (want == nil && got != nil) {
		t.Fatalf("Stop result %v, want %v", got, want)
	}
}
func phase5AckUnbind(t *testing.T, peer interface{ Write([]byte) (int, error) }, sequence uint32) {
	t.Helper()
	frame, _ := wire.EncodeUnbindResponse(sequence)
	if _, err := peer.Write(frame); err != nil {
		t.Fatal(err)
	}
}

func TestPhase5StopIndependentContexts(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, mode := range []string{"short-deadline", "long-deadline", "cancel-waiter", "unbounded-primary"} {
			t.Run(role+"/"+mode, func(t *testing.T) {
				r := phase5New(t, role, phase5Config{})
				peer, conn := r.open(t, "contexts")
				phase4OwnershipInput(t, peer, 1, nil)
				req := phase2Receive(t, r.incoming)
				primary := phase5Deadline(10)
				if mode == "unbounded-primary" {
					primary = phase5Deadline(0)
				}
				primaryDone := make(chan error, 1)
				go func() { primaryDone <- r.stop(primary) }()
				phase5Draining(t, r, conn)
				secondary := phase5Deadline(3)
				if mode == "long-deadline" {
					secondary = phase5Deadline(12)
				}
				secondaryDone := make(chan error, 1)
				go func() { secondaryDone <- r.stop(secondary) }()
				// Logical t=1: the later caller is merely a waiter. At t=3 only its
				// private deadline expires; t=4 is still inside the primary grace period.
				phase5NoValue(t, primaryDone)
				if mode == "long-deadline" {
					primary.finish(context.DeadlineExceeded)
					phase5StopResult(t, primaryDone, context.DeadlineExceeded)
					phase5StopResult(t, secondaryDone, context.DeadlineExceeded)
					if err := req.Reply(nil, StatusOK); err == nil {
						t.Fatal("reply survived primary expiration")
					}
				} else {
					want := error(context.DeadlineExceeded)
					if mode == "cancel-waiter" {
						want = context.Canceled
					}
					secondary.finish(want)
					phase5StopResult(t, secondaryDone, want)
					phase5NoValue(t, primaryDone)
					if err := conn.SendOneWay(nil); !errors.Is(err, ErrStopping) {
						t.Fatalf("fresh send during Stop: %v", err)
					}
					if err := req.Reply([]byte("t=4"), StatusOK); err != nil {
						t.Fatalf("waiter shortened reply grace: %v", err)
					}
					if got := phase3InboundFrame(t, peer); got.Header.Command != wire.CommandStreamResponse || string(got.Body) != "t=4" {
						t.Fatal("response overtaken")
					}
					unbind := phase3InboundFrame(t, peer)
					if unbind.Header.Command != wire.CommandUnbindRequest {
						t.Fatal("missing Unbind")
					}
					phase5AckUnbind(t, peer, unbind.Header.Sequence)
					phase5StopResult(t, primaryDone, nil)
				}
				final := r.registry.stopErr
				if err := r.stop(context.Background()); !errors.Is(err, final) || (final == nil && err != nil) {
					t.Fatal("shared result changed")
				}
			})
		}
	}
}

func TestPhase5StopRepeatRestartAndWaiters(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, forced := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/forced=%t", role, forced), func(t *testing.T) {
				entered, release := make(chan struct{}), make(chan struct{})
				unblock := sync.OnceFunc(func() { close(release) })
				t.Cleanup(unblock)
				r := phase5New(t, role, phase5Config{handlers: Handlers{OnClose: func(ConnectionInfo, error) { close(entered); <-release }}})
				peer, conn := r.open(t, "waiters")
				primary := phase5Deadline(10)
				done := make(chan error, 1)
				if forced {
					phase4OwnershipInput(t, peer, 1, nil)
					phase2Receive(t, r.incoming)
				} else {
					conn.Close()
				}
				go func() { done <- r.stop(primary) }()
				var want error
				if forced {
					phase5Draining(t, r, conn)
					primary.finish(context.DeadlineExceeded)
					want = context.DeadlineExceeded
				}
				phase5StopResult(t, done, want)
				phase2Receive(t, entered)
				before := r.closeCount.Load()
				repeats := make(chan error, 12)
				for i := 0; i < 8; i++ {
					go func() { repeats <- r.stop(context.Background()) }()
				}
				for i := 0; i < 8; i++ {
					phase5StopResult(t, repeats, want)
				}
				for i := 0; i < 3; i++ {
					if err := r.stop(context.Background()); !errors.Is(err, want) || (want == nil && err != nil) {
						t.Fatal("repeat changed Stop result")
					}
				}
				restart := func() {
					if r.client != nil {
						r.client.owner.connector.config.dialContext = func(context.Context, string, string) (net.Conn, error) {
							t.Error("stopped Client dialed")
							return nil, ErrStopped
						}
						if err := r.client.Connect(context.Background()); err == nil {
							t.Fatal("old client restarted")
						}
					} else {
						if err := r.server.Start(); err == nil {
							t.Fatal("old server restarted")
						}
					}
				}
				restart()
				// Three concurrent independent waiters, plus a fresh replacement for the
				// expired one. Background has no deadline and must still wait normally.
				first := phase5Deadline(1)
				second := phase5Deadline(0)
				a, b, c, d := make(chan error, 1), make(chan error, 1), make(chan error, 1), make(chan error, 1)
				go func() { a <- r.wait(first) }()
				go func() { b <- r.wait(second) }()
				go func() { c <- r.wait(context.Background()) }()
				first.finish(context.DeadlineExceeded)
				second.finish(context.Canceled)
				phase5StopResult(t, a, context.DeadlineExceeded)
				phase5StopResult(t, b, context.Canceled)
				go func() { d <- r.wait(context.Background()) }()
				phase5NoValue(t, c)
				phase5NoValue(t, d)
				if r.closeCount.Load() != before {
					t.Fatal("repeat generated OnClose")
				}
				// A fresh instance can work while callbacks from the old owner are held.
				fresh := phase5New(t, role, phase5Config{})
				newPeer, newConn := fresh.open(t, "fresh-owner")
				if err := newConn.SendOneWay([]byte("new-owner")); err != nil {
					t.Fatal(err)
				}
				if frame := phase3InboundFrame(t, newPeer); string(frame.Body) != "new-owner" {
					t.Fatal("fresh owner failed")
				}
				newConn.Close()
				unblock()
				phase5StopResult(t, c, nil)
				phase5StopResult(t, d, nil)
				if err := r.wait(context.Background()); err != nil {
					t.Fatal(err)
				}
				restart()
				if r.closeCount.Load() != 1 {
					t.Fatal("OnClose repeated")
				}
				if err := r.stop(context.Background()); !errors.Is(err, want) || (want == nil && err != nil) {
					t.Fatal("callback completion changed Stop result")
				}
			})
		}
	}
}

func TestPhase5StopCallbackHandoffGaps(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, point := range []string{"application.begin", "completion.begin", "close.begin", "report.begin"} {
			t.Run(role+"/"+point, func(t *testing.T) {
				entered, release := make(chan struct{}), make(chan struct{})
				unblock := sync.OnceFunc(func() { close(release) })
				t.Cleanup(unblock)
				var armed atomic.Bool
				cfg := phase5Config{callbackHook: func(p string) {
					if p == point && armed.CompareAndSwap(true, false) {
						close(entered)
						<-release
					}
				}}
				if point == "report.begin" {
					cfg.hook = func(p string) {
						if p == "reply.encode" {
							panic("handoff report")
						}
					}
					cfg.handlers.OnRequest = func(req IncomingRequest) { _ = req.Reply(nil, StatusOK) }
					cfg.handlers.OnInternalError = func(InternalError) {}
				}
				r := phase5New(t, role, cfg)
				peer, conn := r.open(t, "handoff")
				armed.Store(true)
				switch point {
				case "application.begin", "report.begin":
					phase4OwnershipInput(t, peer, 1, nil)
				case "completion.begin":
					if err := conn.RequestAsync(context.Background(), nil, func(Response, error) {}); err != nil {
						t.Fatal(err)
					}
					frame := phase3InboundFrame(t, peer)
					phase4OwnershipResponse(t, peer, frame.Header.Sequence, nil)
				case "close.begin":
					conn.Close()
				}
				phase2Receive(t, entered)
				conn.Close()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := r.stop(ctx); err != nil {
					t.Fatal(err)
				}
				phase5WaitBlocked(t, r)
				unblock()
				if err := r.wait(ctx); err != nil {
					t.Fatal(err)
				}
				phase3AssertNoCredits(t, r.stats())
			})
		}
	}
	for _, role := range []string{"client", "server"} {
		t.Run(role+"/close-producer", func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			t.Cleanup(unblock)
			var armed atomic.Bool
			r := phase5New(t, role, phase5Config{callbackHook: func(p string) {
				if p == "close.publish" && armed.CompareAndSwap(true, false) {
					close(entered)
					<-release
				}
			}})
			_, conn := r.open(t, "producer")
			armed.Store(true)
			closed := make(chan struct{})
			go func() { conn.Close(); close(closed) }()
			phase2Receive(t, entered)
			r.shutdown()
			phase5WaitBlocked(t, r)
			r.registry.mu.Lock()
			closing, used := r.registry.closing, r.registry.closeUsed
			r.registry.mu.Unlock()
			if closing != 1 || used != 1 {
				t.Fatal("OnClose production not retained")
			}
			unblock()
			phase2Receive(t, closed)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.wait(ctx); err != nil {
				t.Fatal(err)
			}
			if r.closeCount.Load() != 1 {
				t.Fatal("missing/duplicate deferred close")
			}
		})
	}
}

func TestPhase5StopResponseOpportunities(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, mode := range []string{"handler", "saved-reply", "token", "queued", "capacity", "unanswered-deadline", "unanswered-cancel"} {
			t.Run(role+"/"+mode, func(t *testing.T) {
				release := make(chan struct{})
				unblock := sync.OnceFunc(func() { close(release) })
				t.Cleanup(unblock)
				incoming := make(chan IncomingRequest, 4)
				var callbacks atomic.Int32
				cfg := phase5Config{session: SessionConfig{ApplicationConcurrency: 1, OutboundQueueFrames: 1}, workers: WorkerConfig{Application: 1}, handlers: Handlers{OnRequest: func(req IncomingRequest) {
					callbacks.Add(1)
					incoming <- req
					if mode == "handler" || mode == "queued" {
						<-release
					}
				}}}
				r := phase5New(t, role, cfg)
				peer, conn := r.open(t, "response-grace")
				phase4OwnershipInput(t, peer, 1, nil)
				first := phase2Receive(t, incoming)
				if mode == "queued" {
					phase4OwnershipInput(t, peer, 2, nil)
					phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.messages.used.InboundQueueFrames == 1 })
				}
				if mode == "saved-reply" || mode == "token" || mode == "capacity" {
					phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.applicationRunning == 0 })
				}
				if mode == "capacity" {
					if err := conn.SendOneWay([]byte("writing")); err != nil {
						t.Fatal(err)
					}
					phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.messages.used.OutboundQueueFrames == 0 })
					if err := conn.SendOneWay([]byte("queued")); err != nil {
						t.Fatal(err)
					}
				}
				primary := phase5Deadline(10)
				if mode == "unanswered-cancel" {
					primary = phase5Deadline(0)
				}
				done := make(chan error, 1)
				go func() { done <- r.stop(primary) }()
				phase5Draining(t, r, conn)
				if err := conn.SendOneWay(nil); !errors.Is(err, ErrStopping) {
					t.Fatal("Stop accepted new work")
				}
				e, err := selectedEntry(conn.conn, false)
				if err != nil {
					t.Fatal(err)
				}
				e.mu.Lock()
				opportunities, unbind := e.messages.opportunities, e.messages.unbindSent
				e.mu.Unlock()
				if opportunities < 1 || unbind {
					t.Fatal("Unbind overtook response opportunity")
				}
				if mode == "unanswered-deadline" || mode == "unanswered-cancel" {
					phase5NoValue(t, done)
					want := error(context.DeadlineExceeded)
					if mode == "unanswered-cancel" {
						want = context.Canceled
					}
					primary.finish(want)
					phase5StopResult(t, done, want)
					if err := first.Reply(nil, StatusOK); err == nil {
						t.Fatal("reply accepted after forced close")
					}
					return
				}
				reply := func(req IncomingRequest) error {
					if mode == "token" {
						if r.client != nil {
							return r.client.SendResponse(req.ResponseToken(), []byte("delayed"), StatusOK)
						}
						return r.server.SendResponse(req.ResponseToken(), []byte("delayed"), StatusOK)
					}
					return req.Reply([]byte("delayed"), StatusOK)
				}
				if mode == "capacity" {
					if err := reply(first); !errors.Is(err, ErrCapacity) {
						t.Fatalf("reply should fail local capacity: %v", err)
					}
					e.mu.Lock()
					remaining := e.messages.opportunities
					e.mu.Unlock()
					if remaining != 1 {
						t.Fatal("failed response consumed opportunity")
					}
					for _, want := range []string{"writing", "queued"} {
						if f := phase3InboundFrame(t, peer); string(f.Body) != want {
							t.Fatal("output reorder")
						}
					}
					phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.messages.used.ApplicationBytes == 0 })
				}
				if err := reply(first); err != nil {
					t.Fatal(err)
				}
				if mode == "capacity" {
					phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.messages.used.OutboundQueueFrames == 0 })
					// Reply and Token share an accounting marker. The library
					// permits duplicates; the application must avoid them.
					var duplicateErr error
					if r.client != nil {
						duplicateErr = r.client.SendResponse(first.ResponseToken(), []byte("duplicate"), StatusOK)
					} else {
						duplicateErr = r.server.SendResponse(first.ResponseToken(), []byte("duplicate"), StatusOK)
					}
					if duplicateErr != nil {
						t.Fatal(duplicateErr)
					}
					e.mu.Lock()
					remaining := e.messages.opportunities
					e.mu.Unlock()
					if remaining != 0 {
						t.Fatal("same opportunity consumed twice")
					}
				}
				if f := phase3InboundFrame(t, peer); f.Header.Command != wire.CommandStreamResponse || f.Header.Sequence != 1 {
					t.Fatal("reply not written before Unbind")
				}
				if mode == "queued" {
					phase5NoValue(t, done)
					unblock()
					second := phase2Receive(t, incoming)
					if err := reply(second); err != nil {
						t.Fatal(err)
					}
					if f := phase3InboundFrame(t, peer); f.Header.Command != wire.CommandStreamResponse || f.Header.Sequence != 2 {
						t.Fatal("queued response lost")
					}
				}
				if mode == "capacity" {
					if f := phase3InboundFrame(t, peer); f.Header.Command != wire.CommandStreamResponse || string(f.Body) != "duplicate" {
						t.Fatal("accounting test duplicate missing")
					}
				}
				unbindFrame := phase3InboundFrame(t, peer)
				if unbindFrame.Header.Command != wire.CommandUnbindRequest {
					t.Fatal("missing final Unbind")
				}
				e.mu.Lock()
				remaining := e.messages.opportunities
				e.mu.Unlock()
				if remaining != 0 {
					t.Fatal("response opportunity not consumed exactly once")
				}
				phase5AckUnbind(t, peer, unbindFrame.Header.Sequence)
				phase5StopResult(t, done, nil)
				unblock()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := r.wait(ctx); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestPhase5StopInitiatorCancellation(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role, func(t *testing.T) {
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			t.Cleanup(unblock)
			r := phase5New(t, role, phase5Config{handlers: Handlers{OnClose: func(ConnectionInfo, error) { <-release }}})
			peer, conn := r.open(t, "cancel-primary")
			phase4OwnershipInput(t, peer, 1, nil)
			phase2Receive(t, r.incoming)
			result := make(chan error, 4)
			if err := conn.RequestAsync(context.Background(), []byte("unknown"), func(_ Response, err error) { result <- err }, WithMaxResponseBytes(16)); err != nil {
				t.Fatal(err)
			}
			_ = phase3InboundFrame(t, peer)
			primary, waiter := phase5Deadline(0), phase5Deadline(0)
			first, second, third := make(chan error, 1), make(chan error, 1), make(chan error, 1)
			go func() { first <- r.stop(primary) }()
			phase5Draining(t, r, conn)
			go func() { second <- r.stop(waiter) }()
			go func() { third <- r.stop(context.Background()) }()
			waiter.finish(context.Canceled)
			phase5StopResult(t, second, context.Canceled)
			phase5NoValue(t, first)
			primary.finish(context.Canceled)
			phase5StopResult(t, first, context.Canceled)
			phase5StopResult(t, third, context.Canceled)
			phase4OptionsError(t, phase2Receive(t, result), ErrStopped, Unknown)
			for i := 0; i < 3; i++ {
				if err := r.stop(context.Background()); !errors.Is(err, context.Canceled) {
					t.Fatal("initiator cancellation lost")
				}
			}
			phase5WaitBlocked(t, r)
			unblock()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.wait(ctx); err != nil {
				t.Fatal(err)
			}
			phase5NoValue(t, result)
		})
	}
}

func TestPhase5StopRepeatedGenerationsAndSlowSessions(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role, func(t *testing.T) {
			r := phase5New(t, role, phase5Config{})
			for i := 0; i < 20; i++ {
				peer, conn := r.open(t, fmt.Sprintf("repeat-%d", i))
				if err := conn.SendOneWay([]byte("once")); err != nil {
					t.Fatal(err)
				}
				if f := phase3InboundFrame(t, peer); string(f.Body) != "once" {
					t.Fatal("cross-generation replay")
				}
				conn.Close()
				phase2AwaitRegistry(t, r.registry, func() bool {
					return r.registry.active == 0 && r.registry.preBind == 0 && r.registry.readers == 0 && r.registry.writers == 0 && r.registry.timers == 0
				})
			}
			count := 1
			if role == "server" {
				count = 4
			}
			for i := 0; i < count; i++ {
				_, conn := r.open(t, fmt.Sprintf("slow-%d", i))
				if err := conn.SendOneWay([]byte("unread")); err != nil {
					t.Fatal(err)
				}
			}
			primary := phase5Deadline(5)
			done := make(chan error, 5)
			go func() { done <- r.stop(primary) }()
			phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.stopping })
			for i := 0; i < 4; i++ {
				go func() { done <- r.stop(context.Background()) }()
			}
			primary.finish(context.DeadlineExceeded)
			for i := 0; i < 5; i++ {
				phase5StopResult(t, done, context.DeadlineExceeded)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.wait(ctx); err != nil {
				t.Fatal(err)
			}
			phase3AssertNoCredits(t, r.stats())
			if r.closeCount.Load() != int32(20+count) {
				t.Fatalf("close count: %d", r.closeCount.Load())
			}
		})
	}
}

func TestPhase5StopFinalizationRaces(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, order := range []string{"normal-first", "cancel-first", "deadline-first", "race"} {
			t.Run(role+"/"+order, func(t *testing.T) {
				iterations := 1
				if order == "race" {
					iterations = 12
				}
				for i := 0; i < iterations; i++ {
					r := phase5New(t, role, phase5Config{})
					peer, _ := r.open(t, fmt.Sprintf("final-%d", i))
					primary := phase5Deadline(10)
					done := make(chan error, 1)
					go func() { done <- r.stop(primary) }()
					frame := phase3InboundFrame(t, peer)
					if frame.Header.Command != wire.CommandUnbindRequest {
						t.Fatal("missing graceful handshake")
					}
					ack, _ := wire.EncodeUnbindResponse(frame.Header.Sequence)
					var result error
					switch order {
					case "normal-first":
						phase3InboundWrite(t, peer, ack)
						result = phase2Receive(t, done)
						if result != nil {
							t.Fatal(result)
						}
						primary.finish(context.Canceled)
					case "cancel-first", "deadline-first":
						cause := error(context.Canceled)
						if order == "deadline-first" {
							cause = context.DeadlineExceeded
						}
						primary.finish(cause)
						result = phase2Receive(t, done)
						if !errors.Is(result, cause) {
							t.Fatal("first outcome lost")
						}
						_, _ = peer.Write(ack)
					case "race":
						start := make(chan struct{})
						writes := make(chan error, 1)
						go func() { <-start; _, err := peer.Write(ack); writes <- err }()
						go func() { <-start; primary.finish(context.Canceled) }()
						go func() { <-start; primary.finish(context.DeadlineExceeded) }()
						close(start)
						result = phase2Receive(t, done)
						phase2Receive(t, writes)
						if result != nil && !errors.Is(result, context.Canceled) && !errors.Is(result, context.DeadlineExceeded) {
							t.Fatalf("invalid race result: %v", result)
						}
					}
					for j := 0; j < 4; j++ {
						if got := r.stop(context.Background()); got != result {
							t.Fatalf("final result changed %v -> %v", result, got)
						}
					}
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					if err := r.wait(ctx); err != nil {
						t.Fatal(err)
					}
					cancel()
					if r.closeCount.Load() != 1 {
						t.Fatal("race duplicated callback")
					}
					phase3AssertNoCredits(t, r.stats())
				}
			})
		}
	}
}
