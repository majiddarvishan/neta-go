package gofirst

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

type phase2CloseBarrierConn struct {
	net.Conn
	entered, release chan struct{}
	once             sync.Once
}

func (c *phase2CloseBarrierConn) Close() error {
	c.once.Do(func() { close(c.entered); <-c.release })
	return c.Conn.Close()
}

func TestPhase2StopJoinsDetachedConnectionClose(t *testing.T) {
	socket, peer := net.Pipe()
	closing := &phase2CloseBarrierConn{Conn: socket, entered: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(closing.release) })
	defer release()
	defer peer.Close()
	idle := time.Duration(0)
	client, err := NewClient(ClientConfig{
		Address: "pipe:1", SystemID: "close-barrier",
		DialContext: func(context.Context, string, string) (net.Conn, error) { return closing, nil },
		Session:     SessionConfig{EnquireIdle: &idle},
		Handlers:    Handlers{OnRequest: func(IncomingRequest) {}},
	})
	if err != nil {
		t.Fatal(err)
	}
	binding := make(chan error, 1)
	go func() { binding <- phase2AnswerClient(peer, version2, wire.BindBiDirectional) }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := phase2Receive(t, binding); err != nil {
		t.Fatal(err)
	}
	conn, ok := client.Connection()
	if !ok {
		t.Fatal("connection not published")
	}
	closed := make(chan struct{})
	go func() { conn.Close(); close(closed) }()
	phase2Receive(t, closing.entered)
	stopCtx, stopCancel := context.WithCancel(context.Background())
	stopCancel()
	stopped := make(chan error, 1)
	go func() { stopped <- client.Stop(stopCtx) }()
	r := client.owner.connector.owner
	phase2AwaitRegistry(t, r, func() bool { return r.stopped })
	// The entry is detached, but its transport still belongs to this owner.
	select {
	case err := <-stopped:
		t.Fatalf("Stop returned before detached socket Close: %v", err)
	default:
	}
	release()
	phase2Receive(t, closed)
	if err := phase2Receive(t, stopped); !errors.Is(err, context.Canceled) {
		t.Fatalf("Stop result: %v", err)
	}
	if err := client.WaitCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	if err := client.Stop(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("shared Stop result changed: %v", err)
	}
}
