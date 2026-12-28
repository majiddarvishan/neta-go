package gofirst

import (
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

func TestPhase5StopTransportStages(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, stage := range []string{"idle", "bind", "write", "response", "unbind"} {
			t.Run(role+"/"+stage, func(t *testing.T) {
				r := phase5New(t, role, phase5Config{})
				connect := make(chan error, 1)
				if stage == "idle" || stage == "bind" {
					if role == "client" {
						if stage == "bind" {
							socket, peer := net.Pipe()
							defer peer.Close()
							r.dials <- socket
							go func() { connect <- r.client.Connect(context.Background()) }()
							if _, err := readBind(peer, wire.CommandBindRequest); err != nil {
								t.Fatal(err)
							}
						} else {
							go func() { connect <- r.client.Connect(context.Background()) }()
						}
						phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.dials == 1 })
					} else if stage == "bind" {
						socket, peer := net.Pipe()
						defer peer.Close()
						r.listener.accepted <- socket
						phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.preBind == 1 })
					} else {
						phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.acceptors == 1 })
					}
					done := make(chan error, 1)
					go func() { done <- r.stop(context.Background()) }()
					phase5StopResult(t, done, nil)
					if role == "client" {
						if err := phase2Receive(t, connect); err == nil {
							t.Fatal("in-progress Connect survived Stop")
						}
					}
					if r.closeCount.Load() != 0 || r.stats().ActiveSessions != 0 {
						t.Fatal("unpublished setup emitted callback/session")
					}
					return
				}
				peer, conn := r.open(t, "transport-stage")
				result := make(chan error, 4)
				if stage == "write" || stage == "response" {
					if err := conn.RequestAsync(context.Background(), []byte("first"), func(_ Response, err error) { result <- err }, WithMaxResponseBytes(16)); err != nil {
						t.Fatal(err)
					}
					if stage == "response" {
						_ = phase3InboundFrame(t, peer)
					} else {
						phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.messages.used.OutboundQueueFrames == 0 })
						if err := conn.RequestAsync(context.Background(), nil, func(_ Response, err error) { result <- err }, WithMaxResponseBytes(16)); err != nil {
							t.Fatal(err)
						}
					}
				}
				primary := phase5Deadline(10)
				done := make(chan error, 1)
				go func() { done <- r.stop(primary) }()
				phase5Draining(t, r, conn)
				if stage == "unbind" {
					frame := phase3InboundFrame(t, peer)
					if frame.Header.Command != wire.CommandUnbindRequest {
						t.Fatal("no Unbind")
					}
				}
				primary.finish(context.DeadlineExceeded)
				phase5StopResult(t, done, context.DeadlineExceeded)
				if stage == "response" {
					phase4OptionsError(t, phase2Receive(t, result), ErrStopped, Unknown)
				}
				if stage == "write" {
					states := map[SendState]int{}
					for i := 0; i < 2; i++ {
						err := phase2Receive(t, result)
						var reqErr *RequestError
						if !errors.As(err, &reqErr) || !errors.Is(err, ErrStopped) {
							t.Fatalf("forced result: %v", err)
						}
						states[reqErr.SendState]++
					}
					if states[Unknown] != 1 || states[NotSent] != 1 {
						t.Fatalf("forced states: %+v", states)
					}
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := r.wait(ctx); err != nil {
					t.Fatal(err)
				}
				phase3AssertNoCredits(t, r.stats())
			})
		}
	}
}

func phase5BindAttempt(t *testing.T, r *phase5Rig, name string) error {
	t.Helper()
	socket, peer := net.Pipe()
	defer peer.Close()
	_ = peer.SetDeadline(time.Now().Add(5 * time.Second))
	if r.wrap != nil {
		socket = r.wrap(socket)
	}
	if r.server != nil {
		r.listener.accepted <- socket
		frame, encodeErr := wire.EncodeBindRequestV2(11, wire.Bind{Type: wire.BindBiDirectional, SystemID: name})
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}
		if _, err := peer.Write(frame); err != nil {
			return err
		}
		response, err := readBind(peer, wire.CommandBindResponse)
		if err != nil {
			return err
		}
		if response.Header.Status != wire.StatusOK {
			return errBindRejected
		}
		return nil
	}
	r.dials <- socket
	answer := make(chan error, 1)
	go func() { answer <- phase2AnswerClient(peer, version2, wire.BindBiDirectional) }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := r.client.Connect(ctx)
	phase2Receive(t, answer)
	return err
}

func TestPhase5NotificationCloseSlotsAndRollback(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role+"/capacity", func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			t.Cleanup(unblock)
			var first atomic.Bool
			first.Store(true)
			r := phase5New(t, role, phase5Config{limits: OwnerLimits{CloseSlots: 1}, handlers: Handlers{OnClose: func(ConnectionInfo, error) {
				if first.CompareAndSwap(true, false) {
					close(entered)
					<-release
				}
			}}})
			_, conn := r.open(t, "close-one")
			conn.Close()
			phase2Receive(t, entered)
			if err := phase5BindAttempt(t, r, "rejected"); err == nil {
				t.Fatal("Bind admitted without reserved OnClose credit")
			}
			phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.preBind == 0 && len(r.registry.entries) == 0 })
			if r.closeCount.Load() != 1 {
				t.Fatal("rejected Bind emitted OnClose")
			}
			phase5NoValue(t, r.bound)
			unblock()
			phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.closeUsed == 0 })
			peer, fresh := r.open(t, "after-release")
			phase5Roundtrip(t, fresh, peer)
			fresh.Close()
			r.shutdown()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.wait(ctx); err != nil {
				t.Fatal(err)
			}
			if r.closeCount.Load() != 2 {
				t.Fatal("replacement missing OnClose")
			}
		})
	}
	for _, role := range []string{"client", "server"} {
		t.Run(role+"/rollback", func(t *testing.T) {
			var fail atomic.Bool
			fail.Store(true)
			r := phase5New(t, role, phase5Config{limits: OwnerLimits{CloseSlots: 1}, wrap: func(c net.Conn) net.Conn { return &phase5DeadlineFailConn{Conn: c, fail: &fail} }})
			_ = phase5BindAttempt(t, r, "prepublish-fail")
			phase2AwaitRegistry(t, r.registry, func() bool {
				return r.registry.preBind == 0 && len(r.registry.entries) == 0 && r.registry.closeUsed == 0
			})
			if r.closeCount.Load() != 0 {
				t.Fatal("failed prepublication Bind emitted OnClose")
			}
			phase5NoValue(t, r.bound)
			peer, conn := r.open(t, "reused-credit")
			phase5Roundtrip(t, conn, peer)
			conn.Close()
		})
	}
	// Absence of both optional functions consumes neither close nor report credit.
	for _, role := range []string{"client", "server"} {
		t.Run(role+"/optional-absent", func(t *testing.T) {
			r := phase5New(t, role, phase5Config{noClose: true, limits: OwnerLimits{CloseSlots: 1}})
			for i := 0; i < 4; i++ {
				_, conn := r.open(t, fmt.Sprintf("no-callback-%d", i))
				conn.Close()
				phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.preBind == 0 && r.registry.readers == 0 })
			}
			r.registry.mu.Lock()
			defer r.registry.mu.Unlock()
			if r.registry.closeUsed != 0 || r.registry.internalReports != 0 || r.registry.internalSources != 0 {
				t.Fatal("missing optional callback retained credit")
			}
		})
	}
}

type phase5DeadlineFailConn struct {
	net.Conn
	fail *atomic.Bool
}

func (c *phase5DeadlineFailConn) SetDeadline(deadline time.Time) error {
	if deadline.IsZero() && c.fail.CompareAndSwap(true, false) {
		return io.ErrClosedPipe
	}
	return c.Conn.SetDeadline(deadline)
}

func TestPhase5ReconnectActualTransportCauses(t *testing.T) {
	for _, kind := range []string{"write-timeout", "enquire-timeout", "protocol", "peer-unbind"} {
		t.Run(kind, func(t *testing.T) {
			clock := phase5NewClock()
			write, idle, probe := 20*time.Millisecond, time.Millisecond, 20*time.Millisecond
			cfg := phase5Config{reconnect: ReconnectConfig{Enabled: true}, timing: clock.timing()}
			if kind == "write-timeout" {
				cfg.session.WriteTimeout = &write
			}
			if kind == "enquire-timeout" {
				cfg.session.EnquireIdle = &idle
				cfg.session.EnquireTimeout = &probe
			}
			r := phase5New(t, "client", cfg)
			peer, conn := r.open(t, "actual-causes")
			want := error(ErrClosed)
			recover := false
			switch kind {
			case "write-timeout":
				if err := conn.SendOneWay(nil); err != nil {
					t.Fatal(err)
				}
				want = ErrWriteTimeout
				recover = true
			case "enquire-timeout":
				if f := phase3InboundFrame(t, peer); f.Header.Command != wire.CommandEnquireLinkRequest {
					t.Fatal("missing Enquire")
				}
				want = ErrRequestTimeout
				recover = true
			case "protocol":
				frame, _ := wire.EncodeEnquireLinkRequest(91)
				frame[9] = 0
				frame[8] = 0
				frame[7] = 0
				frame[6] = 0
				phase3InboundWrite(t, peer, frame)
				want = ErrProtocol
			case "peer-unbind":
				frame, _ := wire.EncodeUnbindRequest(92)
				phase3InboundWrite(t, peer, frame)
				if f := phase3InboundFrame(t, peer); f.Header.Command != wire.CommandUnbindResponse {
					t.Fatal("missing Unbind response")
				}
			}
			phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.active == 0 && r.registry.readers == 0 && r.registry.writers == 0 })
			if !errors.Is(conn.Stats().LastCloseCause, want) {
				t.Fatalf("actual transport cause: %v", conn.Stats().LastCloseCause)
			}
			if recover {
				phase2Receive(t, clock.ticks)
			} else if clock.waits.Load() != 0 {
				t.Fatal("terminal transport cause recovered")
			}
		})
	}
}
