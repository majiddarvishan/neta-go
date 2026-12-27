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

// A real TCP writer is held after claim, outside the state locks. This allows
// queue credit to be distinguished from buffer credit without scheduler sleeps.
type phase3OutputGate struct {
	net.Conn
	once             sync.Once
	entered, release chan struct{}
}

func (c *phase3OutputGate) Write(p []byte) (int, error) {
	if len(p) >= wire.HeaderSize && p[4] == byte(wire.CommandStreamRequest) {
		c.once.Do(func() { close(c.entered); <-c.release })
	}
	return c.Conn.Write(p)
}

func phase3OutputPair(t *testing.T, role string, session SessionConfig, owner OwnerLimits) (*Client, *Server, *bindRegistry, Connection, func()) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	listener := phase2OwnerListener(t)
	wrap := func(c net.Conn) net.Conn { return &phase3OutputGate{Conn: c, entered: entered, release: release} }
	echo := func(req IncomingRequest) { _ = req.Reply(req.Payload, StatusOK) }
	idle := time.Duration(0)
	serverCfg := ServerConfig{Listener: listener, Session: SessionConfig{EnquireIdle: &idle}, Handlers: Handlers{OnRequest: echo}}
	clientCfg := ClientConfig{Address: listener.Addr().String(), SystemID: "output", Session: SessionConfig{EnquireIdle: &idle}, Handlers: Handlers{OnRequest: echo}}
	session.EnquireIdle = &idle
	if role == "server" {
		listener.wrap = wrap
		serverCfg.Session = session
		serverCfg.OwnerLimits = owner
	} else {
		clientCfg.Session = session
		clientCfg.OwnerLimits = owner
		clientCfg.DialContext = func(ctx context.Context, n, a string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, n, a)
			if err != nil {
				return nil, err
			}
			return wrap(c), nil
		}
	}
	server, err := NewServer(serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(clientCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		unblock()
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
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	phase2AwaitRegistry(t, server.owner.owner, func() bool { return server.owner.owner.active == 1 })
	r := client.owner.connector.owner
	conn, _ := client.Connection()
	if role == "server" {
		r = server.owner.owner
		conn, _ = server.Connection("output")
	}
	if err := conn.SendOneWay([]byte("hold")); err != nil {
		t.Fatal(err)
	}
	phase2Receive(t, entered)
	return client, server, r, conn, unblock
}

func phase3AssertNoCredits(t *testing.T, stats Stats) {
	t.Helper()
	if stats.InboundQueueFrames != 0 || stats.OutboundQueueFrames != 0 || stats.InboundQueueBytes != 0 || stats.OutboundQueueBytes != 0 || stats.ApplicationBytes != 0 || stats.Pending != 0 || stats.AsyncSlots != 0 || stats.ResponseBytes != 0 {
		t.Fatalf("outstanding resource credit: %+v", stats)
	}
}

func TestPhase3OutboundLimitsAndQueuedCancellation(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, scope := range []string{"session", "owner"} {
			for _, resource := range []string{"frames", "bytes", "application-bytes"} {
				t.Run(role+"/"+scope+"/"+resource, func(t *testing.T) {
					session := SessionConfig{OutboundQueueFrames: 8, OutboundQueueBytes: 256, ApplicationBytes: 1024}
					owner := OwnerLimits{OutboundQueueFrames: 16, OutboundQueueBytes: 512, ApplicationBytes: 2048}
					// Every frame is 14 bytes. The blocked writer has left the queue but
					// retains 14 ApplicationBytes, so all three limits admit exactly one more.
					switch resource {
					case "frames":
						if scope == "session" {
							session.OutboundQueueFrames = 1
						} else {
							owner.OutboundQueueFrames = 1
						}
					case "bytes":
						if scope == "session" {
							session.OutboundQueueBytes = 14
						} else {
							owner.OutboundQueueBytes = 14
						}
					case "application-bytes":
						if scope == "session" {
							session.ApplicationBytes = 28
						} else {
							owner.ApplicationBytes = 28
						}
					}
					client, server, r, conn, unblock := phase3OutputPair(t, role, session, owner)
					_ = client
					_ = server
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					results := make(chan error, 2)
					var callbacks atomic.Int32
					done := func(_ Response, err error) { callbacks.Add(1); results <- err }
					if err := conn.RequestAsync(ctx, []byte("next"), done, WithMaxResponseBytes(16)); err != nil {
						t.Fatal(err)
					}
					before := conn.Stats()
					if before.OutboundQueueFrames != 1 || before.OutboundQueueBytes != 14 || before.ApplicationBytes != 28 || before.Pending != 1 || before.AsyncSlots != 1 || before.ResponseBytes != 26 {
						t.Fatalf("wrong reservation: %+v", before)
					}
					// Sync and Async must both reject rather than await writer/queue capacity.
					rejectCtx, rejectCancel := context.WithTimeout(context.Background(), time.Second)
					defer rejectCancel()
					_, err := conn.Request(rejectCtx, []byte("more"), WithMaxResponseBytes(16))
					var reqErr *RequestError
					if !errors.As(err, &reqErr) || reqErr.SendState != NotSent || !errors.Is(err, ErrCapacity) {
						t.Fatalf("Sync admission: %v", err)
					}
					if err := conn.RequestAsync(rejectCtx, []byte("more"), done, WithMaxResponseBytes(16)); !errors.Is(err, ErrCapacity) {
						t.Fatalf("Async admission: %v", err)
					}
					if err := conn.SendOneWay([]byte("more")); !errors.Is(err, ErrCapacity) {
						t.Fatalf("one-way admission: %v", err)
					}
					if callbacks.Load() != 0 {
						t.Fatal("rejected work invoked Completion")
					}
					after := conn.Stats()
					if after.Pending != before.Pending || after.AsyncSlots != before.AsyncSlots || after.ResponseBytes != before.ResponseBytes || after.ApplicationBytes != before.ApplicationBytes || after.OutboundQueueBytes != before.OutboundQueueBytes || after.OutboundQueueFrames != before.OutboundQueueFrames {
						t.Fatalf("rejection changed credit: before=%+v after=%+v", before, after)
					}
					cancel()
					err = phase2Receive(t, results)
					if !errors.As(err, &reqErr) || reqErr.SendState != NotSent || !errors.Is(err, context.Canceled) {
						t.Fatalf("queued cancellation: %v", err)
					}
					phase2AwaitRegistry(t, r, func() bool {
						s := r.messages.used
						return s.Pending == 0 && s.AsyncSlots == 0 && s.ResponseBytes == 0 && s.OutboundQueueBytes == 0 && s.OutboundQueueFrames == 0 && s.ApplicationBytes == 14
					})
					if callbacks.Load() != 1 {
						t.Fatal("accepted cancellation did not complete once")
					}
					// Admission recovers before the blocked write finishes, with its buffer
					// still charged. FIFO writer then completes both frames.
					if err := conn.SendOneWay([]byte("last")); err != nil {
						t.Fatalf("capacity did not recover: %v", err)
					}
					unblock()
					phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 })
					phase3AssertNoCredits(t, conn.Stats())
					phase3AssertNoCredits(t, ownerStats(r))
				})
			}
		}
	}
}

func TestPhase3OwnerOutboundBudgetAcrossSessions(t *testing.T) {
	for _, resource := range []string{"frames", "bytes", "application-bytes"} {
		t.Run(resource, func(t *testing.T) {
			listener := phase2OwnerListener(t)
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			entered := make(chan struct{}, 2)
			// Signal each socket's first Stream claim using a wrapper instead of
			// sharing a close-only notification channel between two connections.
			listener.wrap = func(c net.Conn) net.Conn { return &phase3MultiOutputGate{Conn: c, entered: entered, release: release} }
			idle := time.Duration(0)
			limits := OwnerLimits{OutboundQueueFrames: 16, OutboundQueueBytes: 512, ApplicationBytes: 1024}
			switch resource {
			case "frames":
				limits.OutboundQueueFrames = 2
			case "bytes":
				limits.OutboundQueueBytes = 28
			case "application-bytes":
				limits.ApplicationBytes = 56
			}
			server, err := NewServer(ServerConfig{Listener: listener, Session: SessionConfig{EnquireIdle: &idle, OutboundQueueFrames: 8, OutboundQueueBytes: 256, ApplicationBytes: 512}, OwnerLimits: limits, Handlers: Handlers{OnRequest: func(IncomingRequest) {}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := server.Start(); err != nil {
				t.Fatal(err)
			}
			clients := make([]*Client, 0, 2)
			t.Cleanup(func() {
				unblock()
				for _, c := range clients {
					c.owner.shutdown()
				}
				server.owner.shutdown()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				for _, c := range clients {
					if err := c.WaitCallbacks(ctx); err != nil {
						t.Error(err)
					}
				}
				if err := server.WaitCallbacks(ctx); err != nil {
					t.Error(err)
				}
			})
			handles := make([]Connection, 0, 2)
			for i := 0; i < 2; i++ {
				id := fmt.Sprintf("aggregate-%d", i)
				c, err := NewClient(ClientConfig{Address: listener.Addr().String(), SystemID: id, Session: SessionConfig{EnquireIdle: &idle}, Handlers: Handlers{OnRequest: func(req IncomingRequest) { _ = req.Reply(nil, StatusOK) }}})
				if err != nil {
					t.Fatal(err)
				}
				clients = append(clients, c)
				if err := c.Connect(context.Background()); err != nil {
					t.Fatal(err)
				}
				phase2AwaitRegistry(t, server.owner.owner, func() bool { return server.owner.owner.active == i+1 })
				conn, _ := server.Connection(id)
				handles = append(handles, conn)
				if err := conn.SendOneWay([]byte("hold")); err != nil {
					t.Fatal(err)
				}
				phase2Receive(t, entered)
			}
			for _, c := range handles {
				if err := c.SendOneWay([]byte("next")); err != nil {
					t.Fatal(err)
				}
			}
			for _, c := range handles {
				if err := c.SendOneWay([]byte("full")); !errors.Is(err, ErrCapacity) {
					t.Fatalf("owner did not reject aggregate %s: %v", resource, err)
				}
			}
			stats := server.Stats()
			if stats.OutboundQueueFrames != 2 || stats.OutboundQueueBytes != 28 || stats.ApplicationBytes != 56 {
				t.Fatalf("aggregate exceeded limit: %+v", stats)
			}
			for _, c := range handles {
				s := c.Stats()
				if s.OutboundQueueFrames != 1 || s.OutboundQueueBytes != 14 || s.ApplicationBytes != 28 {
					t.Fatalf("session accounting: %+v", s)
				}
			}
			unblock()
			r := server.owner.owner
			phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 })
			for _, c := range handles {
				phase3AssertNoCredits(t, c.Stats())
			}
			phase3AssertNoCredits(t, server.Stats())
		})
	}
}

type phase3MultiOutputGate struct {
	net.Conn
	once    sync.Once
	entered chan<- struct{}
	release <-chan struct{}
}

func (c *phase3MultiOutputGate) Write(p []byte) (int, error) {
	if len(p) >= 10 && p[4] == byte(wire.CommandStreamRequest) {
		c.once.Do(func() { c.entered <- struct{}{}; <-c.release })
	}
	return c.Conn.Write(p)
}
