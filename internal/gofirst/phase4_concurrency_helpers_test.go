package gofirst

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// Public construction and a real Bind over a pipe keep admission, reader,
// writer and worker paths intact. Only Sequence tests inject a counter.
func phase4ConcurrencyClient(t *testing.T, cfg ClientConfig) (*Client, Connection, net.Conn) {
	t.Helper()
	socket, peer := net.Pipe()
	zero := time.Duration(0)
	cfg.Address, cfg.SystemID = "pipe:1", "phase4-concurrency"
	cfg.Session.EnquireIdle = &zero
	if cfg.Handlers.OnRequest == nil {
		cfg.Handlers.OnRequest = func(IncomingRequest) {}
	}
	cfg.DialContext = func(context.Context, string, string) (net.Conn, error) { return socket, nil }
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = peer.Close()
		client.owner.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.WaitCallbacks(ctx); err != nil {
			t.Error(err)
		}
	})
	answered := make(chan error, 1)
	go func() { answered <- phase2AnswerClient(peer, version2, wire.BindBiDirectional) }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := phase3InboundReceive(t, answered); err != nil {
		t.Fatal(err)
	}
	conn, ok := client.Connection()
	if !ok {
		t.Fatal("missing connection")
	}
	if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return client, conn, peer
}

func phase4ConcurrencyResponse(t *testing.T, peer net.Conn, sequence uint32, payload string) {
	t.Helper()
	frame, err := wire.EncodeStreamResponse(sequence, wire.StatusOK, []byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	phase3InboundWrite(t, peer, frame)
}

func phase4ConcurrencyGate(t *testing.T) (<-chan struct{}, func()) {
	t.Helper()
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	return gate, release
}

func phase4ConcurrencyEntry(c Connection) *bindEntry {
	c.conn.handle.mu.Lock()
	defer c.conn.handle.mu.Unlock()
	return c.conn.handle.entry
}

func phase4ConcurrencyAwaitSlots(t *testing.T, client *Client, slots, pending int) {
	t.Helper()
	r := client.owner.connector.owner
	phase2AwaitRegistry(t, r, func() bool { return r.messages.used.AsyncSlots == slots && r.messages.used.Pending == pending })
}

// Server variant permits several independent sessions on one owner.
func phase4ConcurrencyServer(t *testing.T, cfg ServerConfig) (*Server, func(string) (Connection, net.Conn)) {
	t.Helper()
	listener := &phase3InboundListener{accepted: make(chan net.Conn, 8), closed: make(chan struct{})}
	cfg.Listener = listener
	zero := time.Duration(0)
	cfg.Session.EnquireIdle = &zero
	server, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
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
	return server, func(name string) (Connection, net.Conn) {
		socket, peer := net.Pipe()
		t.Cleanup(func() { _ = peer.Close() })
		_ = peer.SetDeadline(time.Now().Add(5 * time.Second))
		listener.accepted <- socket
		frame, err := wire.EncodeBindRequestV2(0xffffffff, wire.Bind{Type: wire.BindBiDirectional, SystemID: name})
		if err != nil {
			t.Fatal(err)
		}
		phase3InboundWrite(t, peer, frame)
		response := phase3InboundFrame(t, peer)
		if response.Header.Command != wire.CommandBindResponse || response.Header.Status != wire.StatusOK {
			t.Fatalf("Bind=%+v", response.Header)
		}
		phase2AwaitRegistry(t, server.owner.owner, func() bool { e := server.owner.owner.systems[name]; return e != nil && e.published })
		conn, ok := server.Connection(name)
		if !ok {
			t.Fatal("missing published connection")
		}
		return conn, peer
	}
}

func phase4ConcurrencyAsync(t *testing.T, c Connection, ctx context.Context, done Completion) {
	t.Helper()
	if err := c.RequestAsync(ctx, []byte("request"), done, WithMaxResponseBytes(16)); err != nil {
		t.Fatal(err)
	}
}
