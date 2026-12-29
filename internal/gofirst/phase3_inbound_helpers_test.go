package gofirst

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// Pipes retain public construction/Bind/message paths while an unread output is
// a deterministic writer barrier, independent of the OS TCP send-buffer size.
type phase3InboundListener struct {
	accepted chan net.Conn
	closed   chan struct{}
	once     sync.Once
}

func (l *phase3InboundListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.accepted:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *phase3InboundListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}
func (l *phase3InboundListener) Addr() net.Addr { return &net.TCPAddr{} }

type phase3InboundObservedConn struct {
	net.Conn
	measureRead atomic.Bool
	largestRead atomic.Int64
	writes      chan wire.Header
}

func (c *phase3InboundObservedConn) Read(p []byte) (int, error) {
	if c.measureRead.Load() {
		for old := c.largestRead.Load(); int64(len(p)) > old; old = c.largestRead.Load() {
			if c.largestRead.CompareAndSwap(old, int64(len(p))) {
				break
			}
		}
	}
	return c.Conn.Read(p)
}
func (c *phase3InboundObservedConn) Write(p []byte) (int, error) {
	if len(p) >= wire.HeaderSize {
		if h, err := wire.ParseHeader(p[:wire.HeaderSize]); err == nil {
			c.writes <- h
		}
	}
	return c.Conn.Write(p)
}

type phase3InboundBound struct {
	conn    Connection
	release func()
}

type phase3InboundRig struct {
	server    *Server
	listener  *phase3InboundListener
	bound     chan phase3InboundBound
	delivered chan IncomingRequest
	releases  []func()
}

type phase3InboundPeer struct {
	name string
	raw  net.Conn
	obs  *phase3InboundObservedConn
	phase3InboundBound
}

func phase3InboundReceive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for inbound test barrier")
		var zero T
		return zero
	}
}

func newPhase3InboundRig(t *testing.T, cfg ServerConfig) *phase3InboundRig {
	t.Helper()
	rig := &phase3InboundRig{
		listener: &phase3InboundListener{accepted: make(chan net.Conn, 8), closed: make(chan struct{})},
		bound:    make(chan phase3InboundBound, 8), delivered: make(chan IncomingRequest, 32),
	}
	cfg.Listener = rig.listener
	if cfg.Workers.Application == 0 {
		cfg.Workers.Application = 8
	}
	zero := time.Duration(0)
	cfg.Session.EnquireIdle = &zero
	cfg.Handlers = Handlers{
		OnBound: func(c Connection) {
			gate := make(chan struct{})
			rig.bound <- phase3InboundBound{conn: c, release: sync.OnceFunc(func() { close(gate) })}
			<-gate
		},
		OnRequest: func(req IncomingRequest) {
			rig.delivered <- req
			_ = req.Reply([]byte(fmt.Sprint(req.Sequence)), StatusOK)
		},
	}
	var err error
	rig.server, err = NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, release := range rig.releases {
			release()
		}
		rig.server.owner.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := rig.server.WaitCallbacks(ctx); err != nil {
			t.Error(err)
		}
	})
	if err := rig.server.Start(); err != nil {
		t.Fatal(err)
	}
	return rig
}

func (r *phase3InboundRig) peer(t *testing.T, version ProtocolVersion, name string) *phase3InboundPeer {
	t.Helper()
	socket, raw := net.Pipe()
	obs := &phase3InboundObservedConn{Conn: socket, writes: make(chan wire.Header, 64)}
	if err := raw.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	r.listener.accepted <- obs
	encode := wire.EncodeBindRequest
	if version == ProtocolV2 {
		encode = wire.EncodeBindRequestV2
	}
	frame, err := encode(0xffffffff, wire.Bind{Type: wire.BindBiDirectional, SystemID: name})
	if err != nil {
		t.Fatal(err)
	}
	phase3InboundWrite(t, raw, frame)
	response := phase3InboundFrame(t, raw)
	if response.Header.Command != wire.CommandBindResponse || response.Header.Sequence != 0xffffffff || response.Header.Status != wire.StatusOK {
		t.Fatalf("Bind response = %+v", response.Header)
	}
	bound := phase3InboundReceive(t, r.bound)
	if bound.conn.Info().Peer.SystemID != name || bound.conn.Info().Peer.Version != version {
		t.Fatalf("unexpected bound peer: %+v", bound.conn.Info())
	}
	r.releases = append(r.releases, bound.release)
	phase3InboundReceive(t, obs.writes) // Retire the Bind write observation.
	return &phase3InboundPeer{name: name, raw: raw, obs: obs, phase3InboundBound: bound}
}

func phase3InboundWrite(t *testing.T, c net.Conn, p []byte) {
	t.Helper()
	for len(p) != 0 {
		n, err := c.Write(p)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			t.Fatal("write made no progress")
		}
		p = p[n:]
	}
}

func phase3InboundFrame(t *testing.T, c net.Conn) wire.Frame {
	t.Helper()
	var bytes [wire.HeaderSize]byte
	if _, err := io.ReadFull(c, bytes[:]); err != nil {
		t.Fatal(err)
	}
	h, err := wire.ParseHeader(bytes[:])
	if err != nil {
		t.Fatal(err)
	}
	body := make([]byte, int(h.Length)-wire.HeaderSize)
	if _, err := io.ReadFull(c, body); err != nil {
		t.Fatal(err)
	}
	return wire.Frame{Header: h, Body: body}
}

func phase3InboundRequest(t *testing.T, p *phase3InboundPeer, sequence uint32, size int) {
	t.Helper()
	body := make([]byte, size-wire.HeaderSize)
	for i := range body {
		body[i] = byte(i*31 + int(sequence))
	}
	frame, err := wire.EncodeStreamRequest(sequence, body)
	if err != nil {
		t.Fatal(err)
	}
	phase3InboundWrite(t, p.raw, frame)
}

// Read-ahead can finish a peer Write before the preceding admission returns.
// Joining the unmatched response's counter proves processing, not just receipt.
func phase3InboundReadBarrier(t *testing.T, p *phase3InboundPeer) {
	t.Helper()
	before := p.conn.Stats().LateResponses
	entry, err := selectedEntry(p.conn.conn, false)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := wire.EncodeStreamResponse(0xfffffff0, wire.StatusOK, nil)
	if err != nil {
		t.Fatal(err)
	}
	phase3InboundWrite(t, p.raw, frame)
	phase3InboundAwait(t, entry.owner, p.conn.Stats, func(s Stats) bool { return s.LateResponses == before+1 })
}

func phase3InboundBusy(t *testing.T, p *phase3InboundPeer, sequence uint32) {
	t.Helper()
	f := phase3InboundFrame(t, p.raw)
	if f.Header.Command != wire.CommandStreamResponse || f.Header.Status != 0xfe || f.Header.Sequence != sequence || f.Header.Length != wire.HeaderSize || len(f.Body) != 0 {
		t.Fatalf("Busy must retain sequence and have no body: %+v body=%x", f.Header, f.Body)
	}
}

func phase3InboundEcho(t *testing.T, p *phase3InboundPeer, sequence uint32) {
	t.Helper()
	f := phase3InboundFrame(t, p.raw)
	if f.Header.Command != wire.CommandStreamResponse || f.Header.Status != wire.StatusOK || f.Header.Sequence != sequence || string(f.Body) != fmt.Sprint(sequence) {
		t.Fatalf("application response = %+v body=%q; want sequence %d", f.Header, f.Body, sequence)
	}
}

func phase3InboundControl(t *testing.T, p *phase3InboundPeer, sequence uint32) {
	t.Helper()
	frame, err := wire.EncodeEnquireLinkRequest(sequence)
	if err != nil {
		t.Fatal(err)
	}
	phase3InboundWrite(t, p.raw, frame)
	f := phase3InboundFrame(t, p.raw)
	if f.Header.Command != wire.CommandEnquireLinkResponse || f.Header.Status != wire.StatusOK || f.Header.Sequence != sequence || f.Header.Length != wire.HeaderSize {
		t.Fatalf("control response = %+v", f.Header)
	}
}

func phase3InboundAwait(t *testing.T, r *bindRegistry, stats func() Stats, condition func(Stats) bool) Stats {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		r.mu.Lock()
		changed := r.changeLocked()
		r.mu.Unlock()
		got := stats()
		if condition(got) {
			return got
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatalf("timed out waiting for statistics: %+v", got)
			return got
		}
	}
}

func phase3InboundCause(t *testing.T, got Stats, cause string, count, sent, dropped uint64) {
	t.Helper()
	want := map[string]uint64{cause: count}
	if got.SessionQueueFull != want["session-frames"] || got.OwnerQueueFull != want["owner-frames"] || got.SessionQueueBytesFull != want["session-bytes"] || got.OwnerQueueBytesFull != want["owner-bytes"] || got.BusySent != sent || got.BusyDropped != dropped {
		t.Fatalf("cause=%s count=%d BusySent=%d BusyDropped=%d; got %+v", cause, count, sent, dropped, got)
	}
}

func phase3InboundEmpty(t *testing.T, r *phase3InboundRig) {
	t.Helper()
	phase3InboundAwait(t, r.server.owner.owner, r.server.Stats, func(s Stats) bool {
		return s.InboundQueueFrames == 0 && s.InboundQueueBytes == 0 && s.ApplicationBytes == 0 && s.OutboundQueueFrames == 0 && s.OutboundQueueBytes == 0 && s.Pending == 0 && s.ResponseBytes == 0 && s.AsyncSlots == 0
	})
}

func phase3InboundDelivered(t *testing.T, r *phase3InboundRig, sequences ...uint32) {
	t.Helper()
	want := make(map[uint32]bool, len(sequences))
	for _, seq := range sequences {
		want[seq] = true
	}
	for range sequences {
		req := phase3InboundReceive(t, r.delivered)
		if !want[req.Sequence] {
			t.Fatalf("unexpected or duplicate application delivery: %d", req.Sequence)
		}
		delete(want, req.Sequence)
	}
	select {
	case req := <-r.delivered:
		t.Fatalf("rejected request reached application: %d", req.Sequence)
	default:
	}
}
