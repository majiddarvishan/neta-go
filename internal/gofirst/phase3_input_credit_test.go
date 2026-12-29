package gofirst

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func TestPhase3IncompleteInboundFrameReturnsBothCredits(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, ending := range []string{"eof", "assembly-timeout"} {
			t.Run(role+"/"+ending, func(t *testing.T) {
				var calls atomic.Int32
				idle, assembly := time.Duration(0), 200*time.Millisecond
				session := SessionConfig{EnquireIdle: &idle, FrameAssemblyTimeout: &assembly}
				h := Handlers{OnRequest: func(IncomingRequest) { calls.Add(1) }}
				bodyRead, bodyContinue := make(chan struct{}), make(chan struct{})
				releaseBody := sync.OnceFunc(func() { close(bodyContinue) })
				var bodyOnce sync.Once
				observeBody := func(point string) {
					if point == "reader.request-body" {
						bodyOnce.Do(func() { close(bodyRead) })
						<-bodyContinue
					}
				}
				var r *bindRegistry
				var conn Connection
				var peer net.Conn
				var shutdown func()
				var wait func(context.Context) error
				if role == "client" {
					socket, remote := net.Pipe()
					peer = remote
					client, err := NewClient(ClientConfig{Address: "pipe:1", SystemID: "partial", Session: session, Handlers: h, DialContext: func(context.Context, string, string) (net.Conn, error) { return socket, nil }})
					if err != nil {
						t.Fatal(err)
					}
					shutdown = client.owner.shutdown
					wait = client.WaitCallbacks
					r = client.owner.connector.owner
					r.internalTestHook = observeBody
					binding := make(chan error, 1)
					go func() { binding <- phase2AnswerClient(peer, version2, wire.BindBiDirectional) }()
					if err := client.Connect(context.Background()); err != nil {
						t.Fatal(err)
					}
					if err := phase2Receive(t, binding); err != nil {
						t.Fatal(err)
					}
					conn, _ = client.Connection()
				} else {
					listener := phase2OwnerListener(t)
					server, err := NewServer(ServerConfig{Listener: listener, Session: session, Handlers: h})
					if err != nil {
						t.Fatal(err)
					}
					shutdown = server.owner.shutdown
					wait = server.WaitCallbacks
					r = server.owner.owner
					r.internalTestHook = observeBody
					if err := server.Start(); err != nil {
						t.Fatal(err)
					}
					peer, err = net.Dial("tcp", server.Addr().String())
					if err != nil {
						t.Fatal(err)
					}
					phase2SendBind(t, peer, version2, "partial")
					frame := phase3ReadWire(t, peer)
					if frame.Header.Status != wire.StatusOK {
						t.Fatal("Bind failed")
					}
					phase2AwaitRegistry(t, r, func() bool { return r.active == 1 })
					conn, _ = server.Connection("partial")
				}
				t.Cleanup(func() {
					releaseBody()
					_ = peer.Close()
					shutdown()
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					if err := wait(ctx); err != nil {
						t.Error(err)
					}
				})
				frame, _ := wire.EncodeStreamRequest(77, make([]byte, 90))
				phase3WriteWire(t, peer, frame[:11])
				// Read-ahead can consume bytes before reservation. The body
				// checkpoint, outside runtime locks, proves the credit lifetime
				// independently of socket Read sizes or deadline scheduling.
				phase2Receive(t, bodyRead)
				for _, stats := range []Stats{ownerStats(r), conn.Stats()} {
					if stats.InboundQueueFrames != 1 || stats.InboundQueueBytes != 100 || stats.ApplicationBytes != 100 {
						t.Fatalf("body reservation missing: %+v", stats)
					}
				}
				if ending == "eof" {
					_ = peer.Close()
				}
				releaseBody()
				phase2AwaitRegistry(t, r, func() bool { return r.active == 0 && r.readers == 0 && r.writers == 0 && r.timers == 0 })
				phase3AssertNoCredits(t, conn.Stats())
				phase3AssertNoCredits(t, ownerStats(r))
				if calls.Load() != 0 {
					t.Fatal("incomplete frame delivered to OnRequest")
				}
			})
		}
	}
}

func TestPhase3InboundBufferChargedUntilCallbackReturn(t *testing.T) {
	socket, peer := net.Pipe()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	idle := time.Duration(0)
	client, err := NewClient(ClientConfig{Address: "pipe:1", SystemID: "retained", Session: SessionConfig{EnquireIdle: &idle}, DialContext: func(context.Context, string, string) (net.Conn, error) { return socket, nil }, Handlers: Handlers{OnRequest: func(IncomingRequest) { close(entered); <-release }}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		unblock()
		_ = peer.Close()
		client.owner.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.WaitCallbacks(ctx); err != nil {
			t.Error(err)
		}
	})
	binding := make(chan error, 1)
	go func() { binding <- phase2AnswerClient(peer, version2, wire.BindBiDirectional) }()
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := phase2Receive(t, binding); err != nil {
		t.Fatal(err)
	}
	frame, _ := wire.EncodeStreamRequest(78, make([]byte, 90))
	phase3WriteWire(t, peer, frame)
	phase2Receive(t, entered)
	conn, _ := client.Connection()
	for _, stats := range []Stats{conn.Stats(), client.Stats()} {
		if stats.InboundQueueFrames != 0 || stats.InboundQueueBytes != 0 || stats.ApplicationBytes != 100 {
			t.Fatalf("callback released buffer too early: %+v", stats)
		}
	}
	conn.Close()
	for _, stats := range []Stats{conn.Stats(), client.Stats()} {
		if stats.ApplicationBytes != 100 {
			t.Fatalf("Close released running buffer: %+v", stats)
		}
	}
	unblock()
	r := client.owner.connector.owner
	phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 })
	phase3AssertNoCredits(t, conn.Stats())
	phase3AssertNoCredits(t, client.Stats())
}
