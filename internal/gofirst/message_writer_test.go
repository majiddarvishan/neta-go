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

func TestMessageWriterKeepsQueuedRequestCancellable(t *testing.T) {
	h := phase3NewWriteHarness(t, SessionConfig{})
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var calls atomic.Int32
	conn, _, peer := h.connect(t, func(c net.Conn, p []byte) (int, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return c.Write(p)
	})
	if err := h.client.SendOneWay([]byte("current")); err != nil {
		t.Fatal(err)
	}
	phase2Receive(t, entered)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := phase3StartWriteRequest(t, h.client, true, ctx, []byte("cancelled"))
	if stats := conn.Stats(); stats.OutboundQueueFrames != 1 {
		t.Fatalf("next frame was preselected: %+v", stats)
	}
	cancel()
	phase3AssertRequestError(t, phase2Receive(t, request.result), context.Canceled, NotSent)
	phase3WaitWriteConsumers(t, h)
	phase3AssertWriteCredits(t, h, conn, 0, 0, int64(wire.HeaderSize+len("current")))
	unblock()
	if f := phase3ReadWriteFrame(t, peer); string(f.Body) != "current" {
		t.Fatal("wrong current frame")
	}
	if err := h.client.SendOneWay([]byte("next")); err != nil {
		t.Fatal(err)
	}
	if f := phase3ReadWriteFrame(t, peer); string(f.Body) != "next" {
		t.Fatal("cancelled frame sent or FIFO changed")
	}
	r := h.client.owner.connector.owner
	phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 })
	phase3AssertSingleWriteResult(t, request)
}

func TestMessageWriterRegisteredWorkAndIdleResume(t *testing.T) {
	h := phase3NewWriteHarness(t, SessionConfig{})
	r := h.client.owner.connector.owner
	var e *bindEntry
	var calls atomic.Int32
	var missing atomic.Bool
	r.internalTestHook = func(point string) {
		if point != "writer.frame" {
			return
		}
		e.mu.Lock()
		r.mu.Lock()
		if e.internalActive < 1 || e.messages.used.OutboundQueueFrames != 0 || e.messages.used.ApplicationBytes == 0 {
			missing.Store(true)
		}
		calls.Add(1)
		r.mu.Unlock()
		e.mu.Unlock()
	}
	conn, _, peer := h.connect(t, nil)
	e, _ = selectedEntry(conn.conn, false)
	for i := 0; i < 20; i++ {
		if err := h.client.SendOneWay([]byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
		f := phase3ReadWriteFrame(t, peer)
		if len(f.Body) != 1 || f.Body[0] != byte(i) {
			t.Fatal("idle resume lost FIFO")
		}
		phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 })
	}
	if calls.Load() != 20 || missing.Load() {
		t.Fatalf("work registration: calls=%d missing=%v", calls.Load(), missing.Load())
	}
	_ = peer.Close()
	phase2AwaitRegistry(t, r, func() bool { return r.active == 0 })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.client.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.client.WaitCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	phase3AssertNoCredits(t, conn.Stats())
	phase3AssertNoCredits(t, h.client.Stats())
}
