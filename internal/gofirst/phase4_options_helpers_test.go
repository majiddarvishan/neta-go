package gofirst

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// A real public owner and a scripted wire peer keep response arrival under test
// control. Neither admission nor delivery is inferred from a scheduling delay.
type phase4OptionsRig struct {
	client   *Client
	server   *Server
	conn     Connection
	registry *bindRegistry
	peer     net.Conn
	observed *phase3InboundObservedConn
	receiver string
}

func phase4OptionsNew(t *testing.T, receiver string, version ProtocolVersion, session SessionConfig, owner OwnerLimits) *phase4OptionsRig {
	t.Helper()
	r := &phase4OptionsRig{receiver: receiver}
	if receiver == "Server" {
		inbound := newPhase3InboundRig(t, ServerConfig{Session: session, OwnerLimits: owner})
		p := inbound.peer(t, version, "options-peer")
		p.release()
		r.server, r.conn, r.peer, r.observed = inbound.server, p.conn, p.raw, p.obs
		r.registry = r.server.owner.owner
	} else {
		idle := time.Duration(0)
		session.EnquireIdle = &idle
		socket, peer := net.Pipe()
		obs := &phase3InboundObservedConn{Conn: socket, writes: make(chan wire.Header, 128)}
		c, err := NewClient(ClientConfig{Address: "pipe:1", SystemID: "options-client", Version: version, Session: session, OwnerLimits: owner,
			DialContext: func(context.Context, string, string) (net.Conn, error) { return obs, nil },
			Handlers:    Handlers{OnRequest: func(IncomingRequest) {}},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = peer.Close()
			c.owner.shutdown()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := c.WaitCallbacks(ctx); err != nil {
				t.Error(err)
			}
		})
		_ = peer.SetDeadline(time.Now().Add(10 * time.Second))
		bound := make(chan error, 1)
		go func() { bound <- phase2AnswerClient(peer, protocolVersion(version), wire.BindBiDirectional) }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := c.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		if err := phase2Receive(t, bound); err != nil {
			t.Fatal(err)
		}
		conn, ok := c.Connection()
		if !ok {
			t.Fatal("missing connection")
		}
		phase2Receive(t, obs.writes)
		r.client, r.conn, r.peer, r.observed = c, conn, peer, obs
		r.registry = c.owner.connector.owner
	}
	return r
}

type phase4OptionsResult struct {
	response Response
	err      error
}
type phase4OptionsCall struct {
	result chan phase4OptionsResult
	calls  atomic.Int32
}

func (r *phase4OptionsRig) request(ctx context.Context, async bool, done Completion, opts ...RequestOption) (Response, error) {
	if async {
		switch r.receiver {
		case "Client":
			return Response{}, r.client.RequestAsync(ctx, []byte("request"), done, opts...)
		case "Server":
			return Response{}, r.server.RequestAsync(ctx, "options-peer", []byte("request"), done, opts...)
		default:
			return Response{}, r.conn.RequestAsync(ctx, []byte("request"), done, opts...)
		}
	}
	switch r.receiver {
	case "Client":
		return r.client.Request(ctx, []byte("request"), opts...)
	case "Server":
		return r.server.Request(ctx, "options-peer", []byte("request"), opts...)
	default:
		return r.conn.Request(ctx, []byte("request"), opts...)
	}
}
func (r *phase4OptionsRig) start(t *testing.T, ctx context.Context, async bool, opts ...RequestOption) *phase4OptionsCall {
	t.Helper()
	c := &phase4OptionsCall{result: make(chan phase4OptionsResult, 4)}
	done := func(response Response, err error) { c.calls.Add(1); c.result <- phase4OptionsResult{response, err} }
	if async {
		_, err := r.request(ctx, true, done, opts...)
		if err != nil {
			t.Fatalf("admission: %v", err)
		}
	} else {
		go func() { v, err := r.request(ctx, false, nil, opts...); done(v, err) }()
	}
	return c
}
func (r *phase4OptionsRig) stats() Stats {
	if r.client != nil {
		return r.client.Stats()
	}
	return r.server.Stats()
}
func (r *phase4OptionsRig) credits(t *testing.T, bytes int64, pending int) {
	t.Helper()
	for _, s := range []Stats{r.stats(), r.conn.Stats()} {
		if s.ResponseBytes != bytes || s.Pending != pending {
			t.Fatalf("credits %+v, want bytes=%d pending=%d", s, bytes, pending)
		}
	}
}
func (r *phase4OptionsRig) empty(t *testing.T) {
	t.Helper()
	phase3InboundAwait(t, r.registry, r.stats, func(s Stats) bool {
		return s.Pending == 0 && s.ResponseBytes == 0 && s.AsyncSlots == 0 && s.OutboundQueueFrames == 0 && s.ApplicationBytes == 0
	})
	phase3AssertNoCredits(t, r.conn.Stats())
}
func (r *phase4OptionsRig) frame(t *testing.T) wire.Frame {
	t.Helper()
	f := phase3ReadWriteFrame(t, r.peer)
	if f.Header.Command != wire.CommandStreamRequest {
		t.Fatalf("unexpected frame %+v", f.Header)
	}
	return f
}
func (r *phase4OptionsRig) reply(t *testing.T, seq uint32, payload []byte) {
	t.Helper()
	b, err := wire.EncodeStreamResponse(seq, wire.StatusOK, payload)
	if err != nil {
		t.Fatal(err)
	}
	phase3InboundWrite(t, r.peer, b)
}
func phase4OptionsError(t *testing.T, err, cause error, state SendState) {
	t.Helper()
	if _, ok := err.(*RequestError); !ok {
		t.Fatalf("not direct RequestError: %T %v", err, err)
	}
	for _, wrapped := range []error{err, fmt.Errorf("outer: %w", err)} {
		var request *RequestError
		if !errors.As(wrapped, &request) || request.SendState != state || !errors.Is(wrapped, cause) {
			t.Fatalf("error %v, want %v/%v", wrapped, cause, state)
		}
	}
}
func (r *phase4OptionsRig) reject(t *testing.T, ctx context.Context, async bool, cause error, opts ...RequestOption) {
	t.Helper()
	r.empty(t)
	// All owner mutations use this lock. The monotonically advancing sequence and
	// write observations detect admission/traffic, including quickly retired work.
	r.registry.mu.Lock()
	before := r.conn.conn.handle.entry.messages.next
	r.registry.mu.Unlock()
	for {
		select {
		case <-r.observed.writes:
			continue
		default:
			goto drained
		}
	}
drained:
	var calls, admissionBoundary atomic.Int32
	// This hook precedes every capacity check and reservation. Invalid options
	// and pre-canceled contexts must never even reach that boundary, excluding
	// transient reserve-and-rollback implementations as well as leaked credit.
	r.registry.beforeAdmission = func() { admissionBoundary.Add(1) }
	_, err := r.request(ctx, async, func(Response, error) { calls.Add(1) }, opts...)
	r.registry.beforeAdmission = nil
	if admissionBoundary.Load() != 0 {
		t.Fatal("local validation reached reservation boundary")
	}
	phase4OptionsError(t, err, cause, NotSent)
	r.credits(t, 0, 0)
	r.registry.mu.Lock()
	after := r.conn.conn.handle.entry.messages.next
	r.registry.mu.Unlock()
	if before != after || calls.Load() != 0 {
		t.Fatalf("rejection admitted: sequence %d -> %d callbacks %d", before, after, calls.Load())
	}
	select {
	case h := <-r.observed.writes:
		t.Fatalf("rejection wrote %+v", h)
	default:
	}
}
func phase4OptionsGet(t *testing.T, c *phase4OptionsCall) phase4OptionsResult {
	t.Helper()
	v := phase2Receive(t, c.result)
	if c.calls.Load() != 1 {
		t.Fatal("result not unique")
	}
	return v
}
