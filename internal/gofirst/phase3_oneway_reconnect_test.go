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

func TestPhase3OneWayNoReplayOnAutomaticRecovery(t *testing.T) {
	sockets := make(chan net.Conn, 2)
	bounds := make(chan Connection, 2)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	idle, delay := time.Duration(0), time.Millisecond
	var dials atomic.Int32
	client, err := NewClient(ClientConfig{Address: "pipe:1", SystemID: "oneway-recovery", Session: SessionConfig{EnquireIdle: &idle}, Reconnect: ReconnectConfig{Enabled: true, InitialDelay: &delay, MaxDelay: &delay}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		dials.Add(1)
		select {
		case c := <-sockets:
			return c, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}, Handlers: Handlers{OnRequest: func(IncomingRequest) {}, OnBound: func(c Connection) { bounds <- c }}})
	if err != nil {
		t.Fatal(err)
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
	first, peer := net.Pipe()
	defer peer.Close()
	stepped := &phase3WriteConn{Conn: first, write: func(raw net.Conn, p []byte) (int, error) { close(entered); <-release; return raw.Write(p) }}
	sockets <- stepped
	binding := make(chan error, 1)
	go func() { binding <- phase2AnswerClient(peer, version2, wire.BindBiDirectional) }()
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := phase2Receive(t, binding); err != nil {
		t.Fatal(err)
	}
	old := phase2Receive(t, bounds)
	stepped.armed.Store(true)
	if err := client.SendOneWay([]byte("old writing")); err != nil {
		t.Fatal(err)
	}
	phase2Receive(t, entered)
	if err := client.SendOneWay([]byte("old queued")); err != nil {
		t.Fatal(err)
	}
	if s := old.Stats(); s.Pending != 0 || s.ResponseBytes != 0 || s.AsyncSlots != 0 || s.OutboundQueueFrames != 1 {
		t.Fatalf("one-way created response obligation: %+v", s)
	}
	second, replacement := net.Pipe()
	defer replacement.Close()
	sockets <- second
	rebound := make(chan error, 1)
	go func() { rebound <- phase2AnswerClient(replacement, version2, wire.BindBiDirectional) }()
	// EOF triggers the real enabled recovery supervisor, not a manual Connect.
	_ = peer.Close()
	if err := phase2Receive(t, rebound); err != nil {
		t.Fatal(err)
	}
	fresh := phase2Receive(t, bounds)
	if fresh.Info().ID == old.Info().ID {
		t.Fatal("automatic recovery reused generation")
	}
	if err := client.SendOneWay([]byte("fresh only")); err != nil {
		t.Fatal(err)
	}
	frame := phase3ReadWire(t, replacement)
	if frame.Header.Command != wire.CommandStreamRequest || string(frame.Body) != "fresh only" {
		t.Fatalf("old frame replayed: %+v", frame)
	}
	unblock()
	r := client.owner.connector.owner
	phase2AwaitRegistry(t, r, func() bool { return r.writers == 1 && r.messages.used.ApplicationBytes == 0 && r.reconnects == 0 })
	enquire, _ := wire.EncodeEnquireLinkRequest(707)
	phase3WriteWire(t, replacement, enquire)
	control := phase3ReadWire(t, replacement)
	if control.Header.Command != wire.CommandEnquireLinkResponse || control.Header.Sequence != 707 {
		t.Fatalf("extra replay before control barrier: %+v", control)
	}
	for _, s := range []Stats{client.Stats(), old.Stats(), fresh.Stats()} {
		phase3AssertNoCredits(t, s)
	}
	if dials.Load() != 2 || client.Stats().ReconnectAttempts != 1 {
		t.Fatalf("unexpected attempts: dials=%d stats=%+v", dials.Load(), client.Stats())
	}
}
