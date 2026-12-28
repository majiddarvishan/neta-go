package gofirst

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// The first callback holds Lifecycle while four successive, genuinely bound
// generations fail. No OnClose credit is involved. Both the queue and retained
// producing generations must remain bounded, and network Stop must join none of
// the delivery debt. A separate run releases debt and proves admission recovers.
func TestPhase4InternalReportSaturation(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprintf("stop=%t", stop), func(t *testing.T) {
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			entered := make(chan InternalError, 8)
			listener := &phase3InboundListener{accepted: make(chan net.Conn, 8), closed: make(chan struct{})}
			bound := make(chan Connection, 8)
			idle := time.Duration(0)
			server, err := NewServer(ServerConfig{Listener: listener, MaxBound: 2, MaxPreBind: 2, OwnerLimits: OwnerLimits{CloseSlots: 1}, Session: SessionConfig{EnquireIdle: &idle}, Workers: WorkerConfig{Application: 1, Completion: 1, Lifecycle: 1}, Handlers: Handlers{
				OnRequest:       func(req IncomingRequest) { _ = req.Reply(nil, StatusOK) },
				OnBound:         func(c Connection) { bound <- c },
				OnInternalError: func(event InternalError) { entered <- event; <-release },
			}})
			if err != nil {
				t.Fatal(err)
			}
			r := server.owner.owner
			r.internalTestHook = func(point string) {
				if point == "reply.encode" {
					panic("report debt")
				}
			}
			t.Cleanup(func() {
				unblock()
				server.owner.shutdown()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := server.WaitCallbacks(ctx); err != nil {
					t.Error(err)
				}
			})
			if err := server.Start(); err != nil {
				t.Fatal(err)
			}
			rig := &phase4OwnershipRig{server: server, listener: listener, bound: bound}
			ids := make(map[ConnectionID]bool)
			for i := 0; i < 4; i++ {
				peer, conn := rig.peer(t, fmt.Sprintf("generation-%d", i))
				ids[conn.Info().ID] = true
				phase4OwnershipInput(t, peer, uint32(i+1), nil)
				phase2AwaitRegistry(t, r, func() bool {
					return r.active == 0 && r.readers == 0 && r.writers == 0 && r.timers == 0 && r.preBind == 0 && r.applicationRunning == 0 && r.internalReports == i+1
				})
				if i == 0 {
					event := phase2Receive(t, entered)
					if event.ConnectionID == nil || *event.ConnectionID != conn.Info().ID {
						t.Fatal("wrong first report identity")
					}
					delete(ids, *event.ConnectionID)
				}
			}
			r.mu.Lock()
			queue, waiting, sources, workers := len(r.internalEvents), len(r.internalWaiting), r.internalSources, r.lifecycleWorkers
			r.mu.Unlock()
			if queue != 1 || waiting != 2 || sources != 4 || workers != 1 {
				t.Fatalf("unbounded/missing debt: queue=%d waiting=%d sources=%d workers=%d", queue, waiting, sources, workers)
			}
			// Repeated fresh attempts are rejected without creating more sources.
			for i := 0; i < 8; i++ {
				socket, peer := net.Pipe()
				listener.accepted <- socket
				_ = peer.SetReadDeadline(time.Now().Add(5 * time.Second))
				var b [1]byte
				if _, err := peer.Read(b[:]); err == nil {
					t.Fatal("saturated source admitted")
				}
				_ = peer.Close()
			}
			r.mu.Lock()
			if r.internalSources != 4 || r.internalReports != 4 {
				t.Error("rejected attempts grew report debt")
			}
			r.mu.Unlock()
			waitCtx, cancelWait := context.WithCancel(context.Background())
			cancelWait()
			if err := server.WaitCallbacks(waitCtx); !errors.Is(err, context.Canceled) {
				t.Fatalf("early callbacks completion: %v", err)
			}
			if stop {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := server.Stop(ctx); err != nil {
					t.Fatalf("network Stop waited for reports: %v", err)
				}
				if err := server.WaitCallbacks(waitCtx); !errors.Is(err, context.Canceled) {
					t.Fatal("Stop lost reporting debt")
				}
			}
			unblock()
			for i := 0; i < 3; i++ {
				event := phase2Receive(t, entered)
				if event.Scope != ScopeConnection || event.ConnectionID == nil || !ids[*event.ConnectionID] || !errors.Is(event.Cause, ErrInternal) || len(event.Stack) == 0 {
					t.Fatalf("bad/duplicate report: %+v", event)
				}
				delete(ids, *event.ConnectionID)
			}
			phase2AwaitRegistry(t, r, func() bool { return r.internalReports == 0 && r.internalSources == 0 })
			if !stop {
				peer, conn := rig.peer(t, "recovered-admission")
				if err := conn.SendOneWay([]byte("fresh")); err != nil {
					t.Fatal(err)
				}
				if got := phase3InboundFrame(t, peer); string(got.Body) != "fresh" {
					t.Fatal("admission did not recover")
				}
				conn.Close()
			}
			server.owner.shutdown()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := server.WaitCallbacks(ctx); err != nil {
				t.Fatal(err)
			}
			phase3AssertNoCredits(t, server.Stats())
			select {
			case event := <-entered:
				t.Fatalf("extra report: %+v", event)
			default:
			}
		})
	}
}

func TestPhase4InternalClientReportSaturation(t *testing.T) {
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	entered := make(chan InternalError, 4)
	bounds := make(chan Connection, 4)
	sockets := make(chan net.Conn, 4)
	idle := time.Duration(0)
	client, err := NewClient(ClientConfig{Address: "pipe:1", SystemID: "report-client", Session: SessionConfig{EnquireIdle: &idle}, OwnerLimits: OwnerLimits{CloseSlots: 1}, Workers: WorkerConfig{Application: 1, Completion: 1, Lifecycle: 1}, DialContext: func(context.Context, string, string) (net.Conn, error) { return <-sockets, nil }, Handlers: Handlers{OnRequest: func(req IncomingRequest) { _ = req.Reply(nil, StatusOK) }, OnBound: func(c Connection) { bounds <- c }, OnInternalError: func(e InternalError) { entered <- e; <-release }}})
	if err != nil {
		t.Fatal(err)
	}
	r := client.owner.connector.owner
	r.internalTestHook = func(point string) {
		if point == "reply.encode" {
			panic("client report")
		}
	}
	t.Cleanup(func() {
		unblock()
		client.owner.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.WaitCallbacks(ctx); err != nil {
			t.Error(err)
		}
	})
	for i := 0; i < 2; i++ {
		socket, peer := net.Pipe()
		t.Cleanup(func() { _ = peer.Close() })
		sockets <- socket
		bound := make(chan error, 1)
		go func() { bound <- phase2AnswerClient(peer, version2, wire.BindBiDirectional) }()
		if err := client.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := phase2Receive(t, bound); err != nil {
			t.Fatal(err)
		}
		conn := phase2Receive(t, bounds)
		phase4OwnershipInput(t, peer, uint32(i+1), nil)
		phase2AwaitRegistry(t, r, func() bool {
			return r.active == 0 && r.readers == 0 && r.writers == 0 && r.timers == 0 && r.internalReports == i+1
		})
		if !errors.Is(conn.Stats().LastCloseCause, ErrInternal) {
			t.Fatal("lost client cause")
		}
		if i == 0 {
			phase2Receive(t, entered)
		}
	}
	socket, peer := net.Pipe()
	defer peer.Close()
	sockets <- socket
	if err := client.Connect(context.Background()); !errors.Is(err, ErrCapacity) {
		t.Fatalf("unbounded client generations: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Stop(ctx); err != nil {
		t.Fatalf("client Stop waited for callback: %v", err)
	}
	canceled, cancelWait := context.WithCancel(context.Background())
	cancelWait()
	if err := client.WaitCallbacks(canceled); !errors.Is(err, context.Canceled) {
		t.Fatal("lost client delivery debt")
	}
	unblock()
	phase2Receive(t, entered)
	if err := client.WaitCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.internalSources != 0 || r.internalReports != 0 {
		t.Fatal("client source credit leaked")
	}
}

func TestPhase4InternalReportCallbackPanicsEscape(t *testing.T) {
	if os.Getenv("NETA_PHASE4_REPORT_PANIC") == "1" {
		r := phase4InternalServer(t, func(point string) {
			if point == "reply.encode" {
				panic("internal cause")
			}
		}, Handlers{OnRequest: func(req IncomingRequest) { _ = req.Reply(nil, StatusOK) }, OnInternalError: func(InternalError) { panic("unrecovered report callback") }})
		peer, _ := r.peer(t, "report-panic")
		phase4OwnershipInput(t, peer, 1, nil)
		select {}
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestPhase4InternalReportCallbackPanicsEscape$")
	cmd.Env = append(os.Environ(), "NETA_PHASE4_REPORT_PANIC=1")
	output, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil || !strings.Contains(string(output), "panic: unrecovered report callback") {
		t.Fatalf("report callback panic swallowed: err=%v output=%s", err, output)
	}
}

func TestPhase4InternalBindBoundaries(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, version := range []ProtocolVersion{ProtocolV1, ProtocolV2} {
			for _, point := range []string{"bind.read", "bind.write", "bind.deadline"} {
				t.Run(fmt.Sprintf("%s/v%d/%s", role, version, point), func(t *testing.T) {
					listener := &phase3InboundListener{accepted: make(chan net.Conn, 4), closed: make(chan struct{})}
					reports := make(chan InternalError, 4)
					var closes atomic.Int32
					idle := time.Duration(0)
					handlers := Handlers{OnRequest: func(req IncomingRequest) { _ = req.Reply(req.Payload, StatusOK) }, OnClose: func(ConnectionInfo, error) { closes.Add(1) }, OnInternalError: func(e InternalError) { reports <- e }}
					server, err := NewServer(ServerConfig{Listener: listener, Session: SessionConfig{EnquireIdle: &idle}, Handlers: handlers})
					if err != nil {
						t.Fatal(err)
					}
					client, err := NewClient(ClientConfig{Address: "pipe:1", SystemID: "bind-fault", Version: version, Session: SessionConfig{EnquireIdle: &idle}, Handlers: handlers, DialContext: func(context.Context, string, string) (net.Conn, error) {
						socket, peer := net.Pipe()
						listener.accepted <- peer
						return socket, nil
					}})
					if err != nil {
						t.Fatal(err)
					}
					var armed atomic.Bool
					armed.Store(true)
					hook := func(p string) {
						if p == point && armed.CompareAndSwap(true, false) {
							panic("bind frame-local failure")
						}
					}
					if role == "server" {
						server.owner.owner.internalTestHook = hook
					} else {
						client.owner.connector.owner.internalTestHook = hook
					}
					t.Cleanup(func() {
						client.owner.shutdown()
						server.owner.shutdown()
						ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
						defer cancel()
						if err := client.WaitCallbacks(ctx); err != nil {
							t.Error(err)
						}
						if err := server.WaitCallbacks(ctx); err != nil {
							t.Error(err)
						}
					})
					if err := server.Start(); err != nil {
						t.Fatal(err)
					}
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					err = client.Connect(ctx)
					if err == nil {
						t.Fatal("faulty Bind published")
					}
					if role == "client" && !errors.Is(err, ErrInternal) {
						t.Fatalf("client Bind lost internal cause: %v", err)
					}
					event := phase2Receive(t, reports)
					if event.Scope != ScopeConnection || event.ConnectionID == nil || !errors.Is(event.Cause, ErrInternal) || len(event.Stack) == 0 {
						t.Fatalf("Bind report: %+v", event)
					}
					r := server.owner.owner
					if role == "client" {
						r = client.owner.connector.owner
					}
					phase2AwaitRegistry(t, r, func() bool { return r.preBind == 0 && r.internalSources == 0 && r.internalReports == 0 })
					// Local fault reporting does not acknowledge the peer's Bind cleanup.
					remote := server.owner.owner
					phase2AwaitRegistry(t, remote, func() bool { return remote.preBind == 0 && len(remote.entries) == 0 })
					if closes.Load() != 0 {
						t.Fatal("unpublished Bind emitted OnClose")
					}
					if err := client.Connect(ctx); err != nil {
						t.Fatalf("manual retry after Bind fault: %v", err)
					}
					response, err := client.Request(ctx, []byte("new generation"), WithMaxResponseBytes(32))
					if err != nil || string(response.Payload) != "new generation" {
						t.Fatalf("fresh request: %q %v", response.Payload, err)
					}
					conn, ok := client.Connection()
					if !ok {
						t.Fatal("fresh connection absent")
					}
					conn.Close()
					select {
					case e := <-reports:
						t.Fatalf("extra Bind report: %+v", e)
					default:
					}
				})
			}
		}
	}
}

// Both frame-local lanes have started before either panics. Closing the session
// must preserve both independent incidents, even with one report queue slot.
func TestPhase4InternalConcurrentIncidents(t *testing.T) {
	ready := make(chan string, 2)
	initial := make(chan struct{})
	firstReader := sync.OnceFunc(func() { close(initial) })
	fire := make(chan struct{})
	release := sync.OnceFunc(func() { close(fire) })
	var armed atomic.Bool
	reports := make(chan InternalError, 4)
	r := phase4InternalServer(t, func(point string) {
		if point == "reader.header" && !armed.Load() {
			firstReader()
			return
		}
		if armed.Load() && (point == "reader.header" || point == "writer.frame") {
			ready <- point
			<-fire
			panic("independent " + point)
		}
	}, Handlers{OnInternalError: func(e InternalError) { reports <- e }})
	t.Cleanup(release)
	peer, conn := r.peer(t, "concurrent-incidents")
	phase2Receive(t, initial)
	// Wake a reader already inside its first header operation, then arm the
	// next header and Writer independently.
	armed.Store(true)
	enquire, _ := wire.EncodeEnquireLinkRequest(91)
	phase3InboundWrite(t, peer, enquire)
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		seen[phase2Receive(t, ready)] = true
	}
	if !seen["reader.header"] || !seen["writer.frame"] {
		t.Fatal("lanes were not concurrent")
	}
	release()
	for i := 0; i < 2; i++ {
		event := phase2Receive(t, reports)
		if event.Scope != ScopeConnection || event.ConnectionID == nil || *event.ConnectionID != conn.Info().ID {
			t.Fatalf("incident lost: %+v", event)
		}
	}
	registry := r.server.owner.owner
	phase2AwaitRegistry(t, registry, func() bool {
		return registry.internalReports == 0 && registry.internalSources == 0 && registry.readers == 0 && registry.writers == 0 && registry.timers == 0
	})
	phase3AssertNoCredits(t, r.server.Stats())
	select {
	case event := <-reports:
		t.Fatalf("duplicate incident: %+v", event)
	default:
	}
}

func TestPhase4InternalReportCallbackCleanup(t *testing.T) {
	for _, mode := range []string{"recover", "goexit"} {
		t.Run(mode, func(t *testing.T) {
			reports := make(chan InternalError, 4)
			var calls atomic.Int32
			r := phase4InternalServer(t, func(point string) {
				if point == "reply.encode" {
					panic("encoder failure")
				}
			}, Handlers{OnRequest: func(req IncomingRequest) { _ = req.Reply(nil, StatusOK) }, OnInternalError: func(event InternalError) {
				n := calls.Add(1)
				reports <- event
				if n == 1 {
					if mode == "goexit" {
						runtime.Goexit()
					}
					defer func() {
						if got := recover(); got != "application report panic" {
							t.Errorf("wrong report panic: %v", got)
						}
					}()
					panic("application report panic")
				}
			}})
			for i := 0; i < 2; i++ {
				peer, _ := r.peer(t, fmt.Sprintf("callback-%d", i))
				phase4OwnershipInput(t, peer, uint32(i+1), nil)
				if event := phase2Receive(t, reports); !errors.Is(event.Cause, ErrInternal) {
					t.Fatal("wrong report")
				}
				registry := r.server.owner.owner
				phase2AwaitRegistry(t, registry, func() bool { return registry.internalReports == 0 && registry.internalSources == 0 })
			}
			r.server.owner.shutdown()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.server.WaitCallbacks(ctx); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 2 {
				t.Fatal("report repeated or replacement failed")
			}
			phase3AssertNoCredits(t, r.server.Stats())
		})
	}
}
