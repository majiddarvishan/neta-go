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

func phase5Roundtrip(t *testing.T, conn Connection, peer net.Conn) {
	t.Helper()
	result := make(chan phase4OptionsResult, 1)
	if err := conn.RequestAsync(context.Background(), []byte("alive"), func(resp Response, err error) { result <- phase4OptionsResult{resp, err} }, WithMaxResponseBytes(16)); err != nil {
		t.Fatal(err)
	}
	frame := phase3InboundFrame(t, peer)
	if frame.Header.Command != wire.CommandStreamRequest || string(frame.Body) != "alive" {
		t.Fatalf("unexpected old output: %+v %q", frame.Header, frame.Body)
	}
	phase4OwnershipResponse(t, peer, frame.Header.Sequence, []byte("confirmed"))
	if got := phase2Receive(t, result); got.err != nil || string(got.response.Payload) != "confirmed" {
		t.Fatalf("roundtrip: %+v", got)
	}
}

func TestPhase5InternalFailureScopes(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, active := range []bool{false, true} {
			for _, kind := range []string{"shared-damaged", "shared-unknown", "connection"} {
				for _, report := range []bool{false, true} {
					if kind == "connection" && !active {
						continue
					}
					t.Run(fmt.Sprintf("%s/active=%t/%s/report=%t", role, active, kind, report), func(t *testing.T) {
						count := 1
						if role == "server" && active {
							count = 100
						}
						if !active {
							count = 0
						}
						armed := atomic.Bool{}
						ready := make(chan struct{}, 128)
						reports := make(chan InternalError, 4)
						cause := errors.New(kind + " internal failure")
						cfg := phase5Config{maxBound: 102, hook: func(point string) {
							target := "reader.header"
							if !active {
								if role == "server" {
									target = "owner.accept"
								} else {
									target = "bind.deadline"
								}
							}
							if point == target {
								if armed.CompareAndSwap(true, false) {
									if kind == "connection" {
										panic(cause)
									}
									panic(internalFault{cause})
								}
								if active {
									ready <- struct{}{}
								}
							}
						}}
						if report {
							cfg.handlers.OnInternalError = func(event InternalError) { reports <- event }
						}
						if !active {
							armed.Store(true)
						}
						r := phase5New(t, role, cfg)
						independent := phase5New(t, role, phase5Config{})
						independentPeer, independentConn := independent.open(t, "independent")
						peers := make([]net.Conn, 0, count)
						conns := make([]Connection, 0, count)
						for i := 0; i < count; i++ {
							peer, conn := r.open(t, fmt.Sprintf("scope-%d", i))
							peers = append(peers, peer)
							conns = append(conns, conn)
						}
						if active {
							for i := 0; i < count; i++ {
								phase2Receive(t, ready)
							}
							armed.Store(true)
							enquire, _ := wire.EncodeEnquireLinkRequest(61)
							phase3InboundWrite(t, peers[0], enquire)
						} else if role == "client" {
							socket, peer := net.Pipe()
							defer peer.Close()
							r.dials <- socket
							if err := r.client.Connect(context.Background()); !errors.Is(err, ErrInternal) {
								t.Fatalf("zero-active owner not stopped: %v", err)
							}
						}
						wantActive := 0
						wantCloses := count
						scope := ScopeOwner
						if kind == "connection" {
							wantActive = count - 1
							wantCloses = 1
							scope = ScopeConnection
						}
						phase2AwaitRegistry(t, r.registry, func() bool {
							return r.registry.active == wantActive && r.registry.readers == wantActive && r.registry.writers == wantActive && r.registry.timers == wantActive && r.registry.closing == 0 && r.registry.preBind == 0
						})
						phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.closeUsed == wantActive && r.registry.internalReports == 0 })
						if r.closeCount.Load() != int32(wantCloses) {
							t.Fatalf("OnClose count=%d, want%d", r.closeCount.Load(), wantCloses)
						}
						if report {
							event := phase2Receive(t, reports)
							if event.Scope != scope || !errors.Is(event.Cause, ErrInternal) || !errors.Is(event.Cause, cause) || len(event.Stack) == 0 {
								t.Fatalf("scope report: %+v", event)
							}
							if active && (event.ConnectionID == nil || *event.ConnectionID != conns[0].Info().ID) {
								t.Fatal("wrong related connection")
							}
							if !active && role == "server" && event.ConnectionID != nil {
								t.Fatal("invented connection identity")
							}
						}
						phase5NoValue(t, reports)
						phase5Roundtrip(t, independentConn, independentPeer)
						if kind == "connection" {
							for i := 1; i < count; i++ {
								phase5Roundtrip(t, conns[i], peers[i])
							}
							if role == "server" {
								peer, conn := r.open(t, "replacement")
								phase5Roundtrip(t, conn, peer)
								conn.Close()
							}
						} else {
							if r.client != nil {
								if err := r.client.Connect(context.Background()); err == nil {
									t.Fatal("stopped owner restarted")
								}
							} else {
								if err := r.server.Start(); err == nil {
									t.Fatal("stopped server restarted")
								}
							}
							phase3AssertNoCredits(t, r.stats())
						}
					})
				}
			}
		}
	}
}

func TestPhase5InternalImmediateCutPreservesResults(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, owner := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/owner=%t", role, owner), func(t *testing.T) {
				var armed atomic.Bool
				readerReady := make(chan struct{}, 4)
				ready := make(chan struct{}, 1)
				release := make(chan struct{})
				unblock := sync.OnceFunc(func() { close(release) })
				t.Cleanup(unblock)
				headers := make(chan wire.Header, 16)
				reports := make(chan InternalError, 4)
				cause := errors.New("cut immediately")
				r := phase5New(t, role, phase5Config{workers: WorkerConfig{Completion: 1}, wrap: func(c net.Conn) net.Conn { return &phase3InboundObservedConn{Conn: c, writes: headers} }, hook: func(point string) {
					if point == "reader.header" && !armed.Load() {
						readerReady <- struct{}{}
						return
					}
					if point == "reader.header" && armed.CompareAndSwap(true, false) {
						if owner {
							panic(internalFault{cause})
						}
						panic(cause)
					}
				}, handlers: Handlers{OnInternalError: func(event InternalError) { reports <- event }}})
				peer, conn := r.open(t, "immediate")
				settled := make(chan phase4OptionsResult, 1)
				if err := conn.RequestAsync(context.Background(), nil, func(resp Response, err error) { close(ready); <-release; settled <- phase4OptionsResult{resp, err} }, WithMaxResponseBytes(16)); err != nil {
					t.Fatal(err)
				}
				f := phase3InboundFrame(t, peer)
				phase4OwnershipResponse(t, peer, f.Header.Sequence, []byte("settled"))
				phase2Receive(t, ready)
				phase2Receive(t, readerReady)
				phase2Receive(t, readerReady)
				result := make(chan error, 4)
				if err := conn.RequestAsync(context.Background(), []byte("writing"), func(_ Response, err error) { result <- err }, WithMaxResponseBytes(16)); err != nil {
					t.Fatal(err)
				}
				phase2AwaitRegistry(t, r.registry, func() bool {
					return r.registry.messages.used.Pending == 1 && r.registry.messages.used.OutboundQueueFrames == 0
				})
				if err := conn.RequestAsync(context.Background(), []byte("queued"), func(_ Response, err error) { result <- err }, WithMaxResponseBytes(16)); err != nil {
					t.Fatal(err)
				}
				phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.messages.used.OutboundQueueFrames == 1 })
				actualStreams := 0
				for actualStreams < 2 {
					if h := phase2Receive(t, headers); h.Command == wire.CommandStreamRequest {
						actualStreams++
					}
				}
				armed.Store(true)
				enquire, _ := wire.EncodeEnquireLinkRequest(901)
				phase3InboundWrite(t, peer, enquire)
				phase2Receive(t, reports)
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := r.stop(ctx); err != nil {
					t.Fatalf("internal cut waited for callbacks/Unbind: %v", err)
				}
				phase5WaitBlocked(t, r)
				stream, unbind := actualStreams, 0
				for len(headers) > 0 {
					h := <-headers
					if h.Command == wire.CommandStreamRequest {
						stream++
					}
					if h.Command == wire.CommandUnbindRequest {
						unbind++
					}
				}
				if stream != 2 || unbind != 0 {
					t.Fatalf("cut started later output: requests=%d unbind=%d", stream, unbind)
				}
				unblock()
				if got := phase2Receive(t, settled); got.err != nil || string(got.response.Payload) != "settled" {
					t.Fatal("settled result changed")
				}
				states := map[SendState]int{}
				for i := 0; i < 2; i++ {
					err := phase2Receive(t, result)
					var reqErr *RequestError
					if !errors.As(err, &reqErr) || !errors.Is(err, ErrInternal) || !errors.Is(err, cause) {
						t.Fatalf("cut cause: %v", err)
					}
					states[reqErr.SendState]++
				}
				if states[Unknown] != 1 || states[NotSent] != 1 {
					t.Fatalf("cut delivery states: %+v", states)
				}
				if err := r.wait(ctx); err != nil {
					t.Fatal(err)
				}
				phase5NoValue(t, result)
				phase5NoValue(t, reports)
				phase3AssertNoCredits(t, r.stats())
				independent := phase5New(t, role, phase5Config{})
				otherPeer, otherConn := independent.open(t, "outside-domain")
				phase5Roundtrip(t, otherConn, otherPeer)
			})
		}
	}
}

func TestPhase5InternalClientReconnectSuppression(t *testing.T) {
	clock := phase5NewClock()
	readerReady := make(chan struct{})
	firstReader := sync.OnceFunc(func() { close(readerReady) })
	var armed atomic.Bool
	r := phase5New(t, "client", phase5Config{reconnect: ReconnectConfig{Enabled: true}, timing: clock.timing(), hook: func(point string) {
		if point == "reader.header" && !armed.Load() {
			firstReader()
			return
		}
		if point == "reader.header" && armed.CompareAndSwap(true, false) {
			panic("client local incident")
		}
	}})
	peer, conn := r.open(t, "faulted")
	phase2Receive(t, readerReady)
	if err := conn.SendOneWay([]byte("old writing")); err != nil {
		t.Fatal(err)
	}
	phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.messages.used.OutboundQueueFrames == 0 })
	if err := conn.SendOneWay([]byte("old queued")); err != nil {
		t.Fatal(err)
	}
	armed.Store(true)
	enquire, _ := wire.EncodeEnquireLinkRequest(71)
	phase3InboundWrite(t, peer, enquire)
	phase2AwaitRegistry(t, r.registry, func() bool {
		return r.registry.active == 0 && r.registry.readers == 0 && r.registry.writers == 0 && r.registry.timers == 0
	})
	if !errors.Is(conn.Stats().LastCloseCause, ErrInternal) || clock.waits.Load() != 0 || r.stats().ReconnectAttempts != 0 {
		t.Fatal("secondary network error changed internal policy")
	}
	freshPeer, freshConn := r.open(t, "manual-after-fault")
	phase5Roundtrip(t, freshConn, freshPeer)
	_ = freshPeer.Close()
	tick := phase2Receive(t, clock.ticks)
	socket, remote := net.Pipe()
	defer remote.Close()
	r.dials <- socket
	answer := make(chan error, 1)
	go func() { answer <- phase2AnswerClient(remote, version2, wire.BindBiDirectional) }()
	close(tick.release)
	if err := phase2Receive(t, answer); err != nil {
		t.Fatal(err)
	}
	recovered := phase2Receive(t, r.bound)
	phase5Roundtrip(t, recovered, remote)
	if r.stats().ReconnectAttempts != 1 {
		t.Fatal("fresh network EOF failed to recover")
	}
	_ = remote.Close()
	next := phase2Receive(t, clock.ticks)
	if next.delay != tick.delay {
		t.Fatal("recovery did not reset backoff")
	}
}

func TestPhase5InternalApplicationPanicDoesNotReport(t *testing.T) {
	reports := make(chan InternalError, 4)
	recovered := make(chan struct{}, 1)
	r := phase5New(t, "server", phase5Config{handlers: Handlers{OnRequest: func(req IncomingRequest) {
		defer func() {
			if recover() != nil {
				recovered <- struct{}{}
			}
		}()
		if err := req.Reply(nil, StatusOK); err != nil {
			t.Error(err)
		}
		panic("application fault")
	}, OnInternalError: func(event InternalError) { reports <- event }}})
	peer, conn := r.open(t, "application-owned")
	phase4OwnershipInput(t, peer, 1, nil)
	_ = phase3InboundFrame(t, peer)
	phase2Receive(t, recovered)
	conn.Close()
	r.shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.wait(ctx); err != nil {
		t.Fatal(err)
	}
	phase5NoValue(t, reports)
}
