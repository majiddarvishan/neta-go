package gofirst

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

type phase4OwnershipRig struct {
	server   *Server
	listener *phase3InboundListener
	bound    chan Connection
	incoming chan IncomingRequest
}

func phase4OwnershipNew(t *testing.T, handlers Handlers) *phase4OwnershipRig {
	t.Helper()
	r := &phase4OwnershipRig{listener: &phase3InboundListener{accepted: make(chan net.Conn, 8), closed: make(chan struct{})}, bound: make(chan Connection, 8), incoming: make(chan IncomingRequest, 8)}
	bound := handlers.OnBound
	handlers.OnBound = func(c Connection) {
		if bound != nil {
			bound(c)
		}
		r.bound <- c
	}
	if handlers.OnRequest == nil {
		handlers.OnRequest = func(req IncomingRequest) { r.incoming <- req }
	}
	idle := time.Duration(0)
	var err error
	r.server, err = NewServer(ServerConfig{Listener: r.listener, Session: SessionConfig{EnquireIdle: &idle}, Workers: WorkerConfig{Application: 1, Completion: 1, Lifecycle: 1}, Handlers: handlers})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.server.owner.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.server.WaitCallbacks(ctx); err != nil {
			t.Error(err)
		}
	})
	if err := r.server.Start(); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *phase4OwnershipRig) peer(t *testing.T, name string) (net.Conn, Connection) {
	t.Helper()
	socket, raw := net.Pipe()
	t.Cleanup(func() { _ = raw.Close() })
	if err := raw.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	r.listener.accepted <- socket
	frame, err := wire.EncodeBindRequestV2(0xffffffff, wire.Bind{Type: wire.BindBiDirectional, SystemID: name})
	if err != nil {
		t.Fatal(err)
	}
	phase3InboundWrite(t, raw, frame)
	response := phase3InboundFrame(t, raw)
	if response.Header.Command != wire.CommandBindResponse || response.Header.Status != wire.StatusOK {
		t.Fatalf("bind: %+v", response.Header)
	}
	return raw, phase2Receive(t, r.bound)
}

func phase4OwnershipInput(t *testing.T, peer net.Conn, sequence uint32, payload []byte) {
	t.Helper()
	frame, err := wire.EncodeStreamRequest(sequence, payload)
	if err != nil {
		t.Fatal(err)
	}
	phase3InboundWrite(t, peer, frame)
}

func phase4OwnershipResponse(t *testing.T, peer net.Conn, sequence uint32, payload []byte) {
	t.Helper()
	frame, err := wire.EncodeStreamResponse(sequence, wire.StatusOK, payload)
	if err != nil {
		t.Fatal(err)
	}
	phase3InboundWrite(t, peer, frame)
}

func phase4OwnershipIdle(t *testing.T, r *phase4OwnershipRig) {
	t.Helper()
	registry := r.server.owner.owner
	phase2AwaitRegistry(t, registry, func() bool {
		s := registry.messages.used
		return registry.applicationRunning == 0 && registry.messages.completionRunning == 0 && s.ApplicationBytes == 0 && s.Pending == 0 && s.AsyncSlots == 0 && s.ResponseBytes == 0 && s.OutboundQueueFrames == 0 && s.InboundQueueFrames == 0
	})
	phase3AssertNoCredits(t, r.server.Stats())
}

func phase4OwnershipOnce() (<-chan struct{}, func()) {
	ch := make(chan struct{})
	return ch, sync.OnceFunc(func() { close(ch) })
}
