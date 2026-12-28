package gofirst

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

type phase5Config struct {
	wrap               func(net.Conn) net.Conn
	session            SessionConfig
	limits             OwnerLimits
	workers            WorkerConfig
	reconnect          ReconnectConfig
	handlers           Handlers
	hook, callbackHook func(string)
	timing             *reconnectTiming
	noClose            bool
	maxBound           int
}
type phase5Rig struct {
	wrap       func(net.Conn) net.Conn
	client     *Client
	server     *Server
	registry   *bindRegistry
	listener   *phase3InboundListener
	dials      chan net.Conn
	bound      chan Connection
	incoming   chan IncomingRequest
	closes     chan ConnectionInfo
	closeCount atomic.Int32
	role       string
}

func phase5New(t *testing.T, role string, cfg phase5Config) *phase5Rig {
	t.Helper()
	r := &phase5Rig{wrap: cfg.wrap, role: role, dials: make(chan net.Conn, 128), bound: make(chan Connection, 128), incoming: make(chan IncomingRequest, 128), closes: make(chan ConnectionInfo, 128)}
	idle := time.Duration(0)
	if cfg.session.EnquireIdle == nil {
		cfg.session.EnquireIdle = &idle
	}
	h := cfg.handlers
	bound := h.OnBound
	h.OnBound = func(c Connection) {
		if bound != nil {
			bound(c)
		}
		r.bound <- c
	}
	if h.OnRequest == nil {
		h.OnRequest = func(req IncomingRequest) { r.incoming <- req }
	}
	if !cfg.noClose {
		closeHandler := h.OnClose
		h.OnClose = func(info ConnectionInfo, err error) {
			r.closeCount.Add(1)
			r.closes <- info
			if closeHandler != nil {
				closeHandler(info, err)
			}
		}
	}
	var err error
	if role == "server" {
		r.listener = &phase3InboundListener{accepted: make(chan net.Conn, 128), closed: make(chan struct{})}
		r.server, err = NewServer(ServerConfig{Listener: r.listener, Session: cfg.session, OwnerLimits: cfg.limits, Workers: cfg.workers, Handlers: h, MaxBound: cfg.maxBound})
		if err == nil {
			r.registry = r.server.owner.owner
		}
	} else {
		r.client, err = NewClient(ClientConfig{Address: "pipe:1", SystemID: "phase5-client", Session: cfg.session, OwnerLimits: cfg.limits, Workers: cfg.workers, Handlers: h, Reconnect: cfg.reconnect, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			select {
			case c := <-r.dials:
				return c, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}})
		if err == nil {
			r.registry = r.client.owner.connector.owner
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	r.registry.internalTestHook = cfg.hook
	r.registry.callbackTestHook = cfg.callbackHook
	r.registry.reconnectTiming = cfg.timing
	t.Cleanup(func() {
		r.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.wait(ctx); err != nil {
			t.Error(err)
		}
	})
	if role == "server" {
		if err := r.server.Start(); err != nil {
			t.Fatal(err)
		}
	}
	return r
}
func (r *phase5Rig) open(t *testing.T, name string) (net.Conn, Connection) {
	t.Helper()
	socket, peer := net.Pipe()
	if r.wrap != nil {
		socket = r.wrap(socket)
	}
	t.Cleanup(func() { _ = peer.Close() })
	_ = peer.SetDeadline(time.Now().Add(20 * time.Second))
	if r.server != nil {
		r.listener.accepted <- socket
		frame, encodeErr := wire.EncodeBindRequestV2(77, wire.Bind{Type: wire.BindBiDirectional, SystemID: name})
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}
		phase3InboundWrite(t, peer, frame)
		if f := phase3InboundFrame(t, peer); f.Header.Status != wire.StatusOK {
			t.Fatalf("Bind rejected: %+v", f.Header)
		}
	} else {
		r.dials <- socket
		answer := make(chan error, 1)
		go func() { answer <- phase2AnswerClient(peer, version2, wire.BindBiDirectional) }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.client.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		if err := phase2Receive(t, answer); err != nil {
			t.Fatal(err)
		}
	}
	return peer, phase2Receive(t, r.bound)
}
func (r *phase5Rig) stop(ctx context.Context) error {
	if r.client != nil {
		return r.client.Stop(ctx)
	}
	return r.server.Stop(ctx)
}
func (r *phase5Rig) wait(ctx context.Context) error {
	if r.client != nil {
		return r.client.WaitCallbacks(ctx)
	}
	return r.server.WaitCallbacks(ctx)
}
func (r *phase5Rig) shutdown() {
	if r.client != nil {
		r.client.owner.shutdown()
	} else {
		r.server.owner.shutdown()
	}
}
func (r *phase5Rig) stats() Stats {
	if r.client != nil {
		return r.client.Stats()
	}
	return r.server.Stats()
}
func phase5NoValue[T any](t *testing.T, ch <-chan T) {
	t.Helper()
	select {
	case v := <-ch:
		t.Fatalf("unexpected early value: %+v", v)
	default:
	}
}
func phase5Canceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}
func phase5WaitBlocked(t *testing.T, r *phase5Rig) {
	t.Helper()
	if err := r.wait(phase5Canceled()); !errors.Is(err, context.Canceled) {
		t.Fatalf("callbacks ended early: %v", err)
	}
}
func phase5Draining(t *testing.T, r *phase5Rig, c Connection) {
	t.Helper()
	entry, err := selectedEntry(c.conn, false)
	if err != nil {
		t.Fatal(err)
	}
	phase5AwaitEntry(t, entry, func() bool { return entry.messages.draining })
}

// A virtual deadline belongs to the Context, as in production. Advance happens
// explicitly in the test. The owner still consumes Context.Done/Err normally;
// no Stop result, entry state, queue or callback counter is set by the harness.
type phase5Context struct {
	context.Context
	mu          sync.Mutex
	done        chan struct{}
	err         error
	deadline    time.Time
	hasDeadline bool
}

func phase5Deadline(seconds int) *phase5Context {
	return &phase5Context{Context: context.Background(), done: make(chan struct{}), deadline: time.Unix(0, 0).Add(time.Duration(seconds) * time.Second), hasDeadline: seconds > 0}
}
func (c *phase5Context) Done() <-chan struct{}       { return c.done }
func (c *phase5Context) Err() error                  { c.mu.Lock(); defer c.mu.Unlock(); return c.err }
func (c *phase5Context) Deadline() (time.Time, bool) { return c.deadline, c.hasDeadline }
func (c *phase5Context) finish(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		c.err = err
		close(c.done)
	}
}

type phase5Tick struct {
	delay   time.Duration
	release chan struct{}
}
type phase5Clock struct {
	ticks chan phase5Tick
	waits atomic.Int32
}

func phase5NewClock() *phase5Clock { return &phase5Clock{ticks: make(chan phase5Tick, 128)} }
func (c *phase5Clock) timing() *reconnectTiming {
	return &reconnectTiming{jitter: func(n int64) int64 { return n - 1 }, wait: func(ctx context.Context, delay time.Duration) error {
		tick := phase5Tick{delay: delay, release: make(chan struct{})}
		c.waits.Add(1)
		select {
		case c.ticks <- tick:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-tick.release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
}

func phase5AwaitEntry(t *testing.T, e *bindEntry, predicate func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		e.owner.mu.Lock()
		changed := e.owner.changeLocked()
		e.owner.mu.Unlock()
		e.mu.Lock()
		ok := predicate()
		e.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("entry condition not reached")
		}
	}
}
