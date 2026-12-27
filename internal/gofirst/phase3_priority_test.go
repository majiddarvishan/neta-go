package gofirst

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

type phase3SteppedWriter struct {
	net.Conn
	entered chan wire.Header
	permits chan struct{}
	closed  chan struct{}
	once    sync.Once
}

func (c *phase3SteppedWriter) Write(p []byte) (int, error) {
	if len(p) >= wire.HeaderSize && p[4] != byte(wire.CommandBindRequest) {
		header, err := wire.ParseHeader(p[:wire.HeaderSize])
		if err != nil {
			return 0, err
		}
		select {
		case c.entered <- header:
		case <-c.closed:
			return 0, net.ErrClosed
		}
		select {
		case <-c.permits:
		case <-c.closed:
			return 0, net.ErrClosed
		}
	}
	return c.Conn.Write(p)
}
func (c *phase3SteppedWriter) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func phase3ReadWire(t *testing.T, peer net.Conn) wire.Frame {
	t.Helper()
	if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var bytes [wire.HeaderSize]byte
	if _, err := io.ReadFull(peer, bytes[:]); err != nil {
		t.Fatal(err)
	}
	header, err := wire.ParseHeader(bytes[:])
	if err != nil {
		t.Fatal(err)
	}
	body := make([]byte, int(header.Length)-wire.HeaderSize)
	if _, err := io.ReadFull(peer, body); err != nil {
		t.Fatal(err)
	}
	return wire.Frame{Header: header, Body: body}
}
func phase3WriteWire(t *testing.T, peer net.Conn, bytes []byte) {
	t.Helper()
	if err := peer.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := writeBind(peer, bytes); err != nil {
		t.Fatal(err)
	}
}

func TestPhase3WriterPriorityBusyBurstAndUnbind(t *testing.T) {
	socket, peer := net.Pipe()
	stepped := &phase3SteppedWriter{Conn: socket, entered: make(chan wire.Header, 1), permits: make(chan struct{}), closed: make(chan struct{})}
	bound, releaseBound := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(releaseBound) })
	defer unblock()
	requests := make(chan uint32, 2)
	idle := time.Duration(0)
	client, err := NewClient(ClientConfig{Address: "pipe:1", SystemID: "priority", BusyAgreed: true,
		DialContext: func(context.Context, string, string) (net.Conn, error) { return stepped, nil },
		Session:     SessionConfig{InboundQueueFrames: 1, OutboundQueueFrames: 2, BusySlots: 8, BusyBurst: 2, EnquireIdle: &idle},
		Handlers: Handlers{OnBound: func(Connection) { close(bound); <-releaseBound }, OnRequest: func(req IncomingRequest) {
			requests <- req.Sequence
			if err := req.Reply([]byte("answer"), StatusOK); err != nil {
				t.Errorf("Reply: %v", err)
			}
		}},
	})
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
	phase2Receive(t, bound)
	conn, _ := client.Connection()
	r := client.owner.connector.owner
	e, _ := selectedEntry(conn.conn, false)
	if err := client.SendOneWay([]byte("current")); err != nil {
		t.Fatal(err)
	}
	current := phase2Receive(t, stepped.entered)
	if err := client.SendOneWay([]byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := client.SendOneWay([]byte("second")); err != nil {
		t.Fatal(err)
	}
	for seq := uint32(100); seq <= 108; seq++ {
		frame, _ := wire.EncodeStreamRequest(seq, nil)
		phase3WriteWire(t, peer, frame)
	}
	phase2AwaitRegistry(t, r, func() bool { return r.messages.used.SessionQueueFull == 8 })
	enquire := func(seq uint32) {
		frame, _ := wire.EncodeEnquireLinkRequest(seq)
		phase3WriteWire(t, peer, frame)
		if seq != 903 {
			phase2AwaitRegistry(t, r, func() bool { return len(e.messages.controls) == 1 })
		}
	}
	// Only this test goroutine drives the writer. Each observed next header
	// proves the previous write's resource release and selection have completed.
	finish := func(header wire.Header) wire.Frame {
		stepped.permits <- struct{}{}
		frame := phase3ReadWire(t, peer)
		if frame.Header != header {
			t.Fatalf("writer interleaved or changed frame: %+v vs %+v", frame.Header, header)
		}
		return frame
	}
	next := func(command wire.CommandID, seq uint32, status wire.CommandStatus) wire.Header {
		h := phase2Receive(t, stepped.entered)
		if h.Command != command || h.Sequence != seq || h.Status != status {
			t.Fatalf("next frame=%+v want command=%v seq=%d status=%d", h, command, seq, status)
		}
		return h
	}
	enquire(900)
	if frame := finish(current); string(frame.Body) != "current" {
		t.Fatal("wrong first frame")
	}
	finish(next(wire.CommandEnquireLinkResponse, 900, wire.StatusOK))
	firstBusy := next(wire.CommandStreamResponse, 101, 0xfe)
	enquire(901)
	if frame := finish(firstBusy); len(frame.Body) != 0 {
		t.Fatal("Busy has body")
	}
	finish(next(wire.CommandEnquireLinkResponse, 901, wire.StatusOK))
	secondBusy := next(wire.CommandStreamResponse, 102, 0xfe)
	enquire(902)
	finish(secondBusy)
	finish(next(wire.CommandEnquireLinkResponse, 902, wire.StatusOK))
	// Enquire traffic did not reset the count of two consecutive Busy frames.
	firstNormal := phase2Receive(t, stepped.entered)
	if firstNormal.Command != wire.CommandStreamRequest {
		t.Fatalf("normal starved after BusyBurst: %+v", firstNormal)
	}
	if frame := finish(firstNormal); string(frame.Body) != "first" {
		t.Fatal("normal FIFO changed")
	}
	finish(next(wire.CommandStreamResponse, 103, 0xfe))
	finish(next(wire.CommandStreamResponse, 104, 0xfe))
	secondNormal := phase2Receive(t, stepped.entered)
	if secondNormal.Command != wire.CommandStreamRequest {
		t.Fatalf("second normal starved: %+v", secondNormal)
	}
	if frame := finish(secondNormal); string(frame.Body) != "second" {
		t.Fatal("normal FIFO changed")
	}
	finish(next(wire.CommandStreamResponse, 105, 0xfe))
	finish(next(wire.CommandStreamResponse, 106, 0xfe))
	// With no normal output ready, Busy progresses beyond BusyBurst=2.
	finish(next(wire.CommandStreamResponse, 107, 0xfe))
	finish(next(wire.CommandStreamResponse, 108, 0xfe))
	phase2AwaitRegistry(t, r, func() bool {
		return r.messages.used.BusySent == 8 && r.messages.controlBytes == 0 && r.messages.used.ApplicationBytes == 10
	})
	// The remaining ten bytes belong to the accepted request held by OnBound.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	unbound := make(chan error, 1)
	go func() { unbound <- conn.Unbind(ctx) }()
	phase2AwaitRegistry(t, r, func() bool { return e.messages.draining })
	enquire(903)
	finish(next(wire.CommandEnquireLinkResponse, 903, wire.StatusOK))
	select {
	case h := <-stepped.entered:
		t.Fatalf("Unbind overtook accepted reply opportunity: %+v", h)
	default:
	}
	unblock()
	if seq := phase2Receive(t, requests); seq != 100 {
		t.Fatalf("rejected request delivered: %d", seq)
	}
	reply := next(wire.CommandStreamResponse, 100, wire.StatusOK)
	if frame := finish(reply); string(frame.Body) != "answer" {
		t.Fatal("wrong delayed reply")
	}
	unbind := phase2Receive(t, stepped.entered)
	if unbind.Command != wire.CommandUnbindRequest {
		t.Fatalf("expected Unbind after reply: %+v", unbind)
	}
	finish(unbind)
	answer, _ := wire.EncodeUnbindResponse(unbind.Sequence)
	phase3WriteWire(t, peer, answer)
	if err := phase2Receive(t, unbound); err != nil {
		t.Fatal(err)
	}
	select {
	case seq := <-requests:
		t.Fatalf("extra OnRequest: %d", seq)
	default:
	}
	phase3AssertNoCredits(t, conn.Stats())
	phase3AssertNoCredits(t, client.Stats())
	if stats := conn.Stats(); stats.BusySent != 8 || stats.BusyDropped != 0 || stats.SessionQueueFull != 8 {
		t.Fatalf("counter loss: %+v", stats)
	}
}

func TestPhase3UnbindDrainsAcceptedOutputAndRejectsNew(t *testing.T) {
	h := phase3NewWriteHarness(t, SessionConfig{})
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	var once sync.Once
	conn, _, peer := h.connect(t, func(raw net.Conn, p []byte) (int, error) {
		once.Do(func() { close(entered); <-release })
		return raw.Write(p)
	})
	if err := conn.SendOneWay([]byte("writing")); err != nil {
		t.Fatal(err)
	}
	phase2Receive(t, entered)
	for _, payload := range []string{"queued first", "queued second"} {
		if err := conn.SendOneWay([]byte(payload)); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	unbound := make(chan error, 1)
	go func() { unbound <- conn.Unbind(ctx) }()
	r := h.client.owner.connector.owner
	e, _ := selectedEntry(conn.conn, false)
	phase2AwaitRegistry(t, r, func() bool { return e.messages.draining })
	if err := conn.SendOneWay([]byte("new")); !errors.Is(err, ErrStopping) {
		t.Fatalf("new one-way admitted during Unbind: %v", err)
	}
	var callbacks atomic.Int32
	err := conn.RequestAsync(ctx, nil, func(Response, error) { callbacks.Add(1) })
	var requestError *RequestError
	if !errors.As(err, &requestError) || requestError.SendState != NotSent || !errors.Is(err, ErrStopping) {
		t.Fatalf("new request admitted during Unbind: %v", err)
	}
	unblock()
	for _, expected := range []string{"writing", "queued first", "queued second"} {
		frame := phase3ReadWire(t, peer)
		if frame.Header.Command != wire.CommandStreamRequest || string(frame.Body) != expected {
			t.Fatalf("Unbind overtook FIFO output %q: %+v", expected, frame)
		}
	}
	frame := phase3ReadWire(t, peer)
	if frame.Header.Command != wire.CommandUnbindRequest {
		t.Fatalf("expected Unbind after drain: %+v", frame)
	}
	answer, _ := wire.EncodeUnbindResponse(frame.Header.Sequence)
	phase3WriteWire(t, peer, answer)
	if err := phase2Receive(t, unbound); err != nil {
		t.Fatal(err)
	}
	if callbacks.Load() != 0 {
		t.Fatal("rejected request called Completion")
	}
	phase3AssertNoCredits(t, conn.Stats())
	phase3AssertNoCredits(t, h.client.Stats())
}

func TestPhase3BusyRingBoundedReuse(t *testing.T) {
	for _, limit := range []int{1, 3, 7, 64} {
		var queue busyQueue
		var seq uint32 = 1
		for cycle := 0; cycle < 100; cycle++ {
			start := seq
			for i := 0; i < limit; i++ {
				queue.push(seq, limit)
				seq++
			}
			for i := 0; i < limit/2; i++ {
				if got := queue.pop(); got != start+uint32(i) {
					t.Fatalf("ring order %d", got)
				}
			}
			for i := 0; i < limit/2; i++ {
				queue.push(seq, limit)
				seq++
			}
			for i := limit / 2; i < limit+limit/2; i++ {
				if got := queue.pop(); got != start+uint32(i) {
					t.Fatalf("wrapped ring order %d", got)
				}
			}
			if queue.count != 0 || len(queue.sequences) > limit {
				t.Fatalf("ring exceeded bound: %+v", queue)
			}
			for _, value := range queue.sequences {
				if value != 0 {
					t.Fatal("dequeued sequence retained")
				}
			}
		}
	}
}
