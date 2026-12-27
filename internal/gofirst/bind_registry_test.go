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

func phase2Receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("phase-two operation did not finish")
		var zero T
		return zero
	}
}

func phase2Registry(t *testing.T, limits bindLimits, closeEvents bool) *bindRegistry {
	t.Helper()
	r, err := newBindRegistry(limits, closeEvents)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.stop()
		r.mu.Lock()
		events := append([]*closeEvent(nil), r.closeEvents...)
		r.closeEvents = nil
		r.mu.Unlock()
		for _, event := range events {
			event.complete()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.waitQuiescent(ctx); err != nil {
			r.mu.Lock()
			t.Errorf("registry not quiescent: pre=%d active=%d close=%d closing=%d dials=%d acceptors=%d", r.preBind, r.active, r.closeUsed, r.closing, r.dials, r.acceptors)
			r.mu.Unlock()
		}
	})
	return r
}

func phase2Entry(t *testing.T, r *bindRegistry) *bindEntry {
	t.Helper()
	socket, peer := net.Pipe()
	t.Cleanup(func() { _ = peer.Close() })
	e, err := r.begin(context.Background(), socket, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		e.finish(errClosed)
		e.releaseProducer()
	})
	return e
}

func phase2Publish(t *testing.T, e *bindEntry, id string) connection {
	t.Helper()
	if err := e.reserve(bindInfo{SystemID: id, Version: version2, BindType: wire.BindBiDirectional}, false); err != nil {
		t.Fatal(err)
	}
	conn, err := e.publish()
	if err != nil {
		t.Fatal(err)
	}
	e.releaseProducer()
	return conn
}

func phase2Counts(t *testing.T, r *bindRegistry, pending, active, slots int) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.preBind != pending || r.active != active || r.closeUsed != slots {
		t.Fatalf("counts pre/active/close=%d/%d/%d, want=%d/%d/%d", r.preBind, r.active, r.closeUsed, pending, active, slots)
	}
}

func TestPhase2DuplicateBindReservation(t *testing.T) {
	r := phase2Registry(t, bindLimits{maxPreBind: 32}, true)
	const count = 24
	entries := make([]*bindEntry, count)
	for i := range entries {
		entries[i] = phase2Entry(t, r)
	}
	start := make(chan struct{})
	winners := make(chan *bindEntry, count)
	var wg sync.WaitGroup
	for _, entry := range entries {
		wg.Add(1)
		go func(e *bindEntry) {
			defer wg.Done()
			<-start
			if err := e.reserve(bindInfo{SystemID: "shared", Version: version2}, false); err == nil {
				winners <- e
			} else if !errors.Is(err, errDuplicate) {
				t.Errorf("unexpected reserve error: %v", err)
			}
		}(entry)
	}
	close(start)
	wg.Wait()
	close(winners)
	var winner *bindEntry
	for e := range winners {
		if winner != nil {
			t.Fatal("more than one reservation succeeded")
		}
		winner = e
	}
	if winner == nil {
		t.Fatal("no reservation succeeded")
	}
	conn, err := winner.publish()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		entry.releaseProducer()
		if entry != winner {
			entry.finish(errDuplicate)
		}
	}
	phase2Counts(t, r, 0, 1, 1)
	if got, ok := r.connection("shared"); !ok || got.info().ID != conn.info().ID {
		t.Fatal("winning connection not published")
	}
	r.mu.Lock()
	events := len(r.closeEvents)
	r.mu.Unlock()
	if events != 0 {
		t.Fatal("rejected Bind produced a close event")
	}
}

func TestPhase2StopPreventsPublication(t *testing.T) {
	for _, reserved := range []bool{false, true} {
		t.Run(map[bool]string{false: "before-reservation", true: "after-reservation"}[reserved], func(t *testing.T) {
			r := phase2Registry(t, bindLimits{}, true)
			e := phase2Entry(t, r)
			if reserved {
				if err := e.reserve(bindInfo{SystemID: "peer"}, false); err != nil {
					t.Fatal(err)
				}
			}
			r.stop()
			if _, err := e.publish(); err == nil {
				t.Fatal("published after Stop")
			}
			e.releaseProducer()
			phase2Counts(t, r, 0, 0, 0)
			r.mu.Lock()
			defer r.mu.Unlock()
			if len(r.entries) != 0 || len(r.systems) != 0 || len(r.closeEvents) != 0 {
				t.Fatal("failed Bind retained a reservation or produced OnClose")
			}
		})
	}
}

func TestPhase2CloseCreditLifetime(t *testing.T) {
	r := phase2Registry(t, bindLimits{closeSlots: 1}, true)
	first := phase2Publish(t, phase2Entry(t, r), "peer")
	first.close()
	event, err := r.takeClose(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(event.complete)
	second := phase2Entry(t, r)
	if err := second.reserve(bindInfo{SystemID: "peer"}, false); !errors.Is(err, errCapacity) {
		t.Fatalf("admitted without close credit: %v", err)
	}
	second.finish(errCapacity)
	second.releaseProducer()
	phase2Counts(t, r, 0, 0, 1)
	if event.info.ID != first.info().ID || event.info.State != "closed" || !errors.Is(event.cause, errClosed) {
		t.Fatal("close event lost original identity/cause")
	}
	event.complete()
	event.complete()
	phase2Counts(t, r, 0, 0, 0)
	rollback := phase2Entry(t, r)
	if err := rollback.reserve(bindInfo{SystemID: "peer"}, false); err != nil {
		t.Fatal(err)
	}
	rollback.finish(errProtocol)
	rollback.finish(errProtocol)
	rollback.releaseProducer()
	phase2Counts(t, r, 0, 0, 0)
	phase2Publish(t, phase2Entry(t, r), "peer")
}

func TestPhase2OldGenerationCannotAffectReplacement(t *testing.T) {
	r := phase2Registry(t, bindLimits{closeSlots: 2}, true)
	oldEntry := phase2Entry(t, r)
	old := phase2Publish(t, oldEntry, "peer")
	old.close()
	oldEvent, err := r.takeClose(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(oldEvent.complete)
	fresh := phase2Publish(t, phase2Entry(t, r), "peer")
	if old.info().ID == fresh.info().ID || old.info().Peer.SystemID != fresh.info().Peer.SystemID {
		t.Fatal("ConnectionID did not separate generations")
	}
	old.close()
	oldEntry.finish(errProtocol)
	oldEvent.complete()
	lookup, ok := r.connection("peer")
	if !ok || lookup.info().ID != fresh.info().ID || lookup.info().State != "bound" {
		t.Fatal("late close removed replacement")
	}
	old.handle.mu.Lock()
	detached := old.handle.entry == nil && old.handle.info.State == "closed"
	old.handle.mu.Unlock()
	if !detached {
		t.Fatal("retained handle still owns retired session/owner")
	}
	if oldEvent.info.ID != old.info().ID {
		t.Fatal("late event was attributed to replacement")
	}
}

func TestPhase2CancellationRetainsLiveProducerSlot(t *testing.T) {
	r := phase2Registry(t, bindLimits{maxPreBind: 1}, false)
	socket, peer := net.Pipe()
	defer peer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	e, err := r.begin(ctx, socket, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer e.releaseProducer()
	cancel()
	phase2Receive(t, e.done)
	phase2Counts(t, r, 1, 0, 0)
	socket2, peer2 := net.Pipe()
	defer peer2.Close()
	if _, err := r.begin(context.Background(), socket2, time.Second); !errors.Is(err, errCapacity) {
		t.Fatalf("live canceled producer slot recycled: %v", err)
	}
	e.releaseProducer()
	phase2Publish(t, phase2Entry(t, r), "replacement")
}

func TestPhase2BoundCapacityIncludesReservations(t *testing.T) {
	r := phase2Registry(t, bindLimits{maxBound: 1}, false)
	a := phase2Entry(t, r)
	b := phase2Entry(t, r)
	if err := a.reserve(bindInfo{SystemID: "a"}, false); err != nil {
		t.Fatal(err)
	}
	if err := b.reserve(bindInfo{SystemID: "b"}, false); !errors.Is(err, errCapacity) {
		t.Fatalf("second reservation exceeded bound limit: %v", err)
	}
	a.finish(errProtocol)
	if err := b.reserve(bindInfo{SystemID: "b"}, false); err != nil {
		t.Fatal(err)
	}
}

func TestPhase2OwnerIdentityAndCapacityAreIndependent(t *testing.T) {
	a := phase2Registry(t, bindLimits{maxBound: 1}, false)
	b := phase2Registry(t, bindLimits{maxBound: 1}, false)
	first := phase2Publish(t, phase2Entry(t, a), "same-peer")
	second := phase2Publish(t, phase2Entry(t, b), "same-peer")
	if first.info().ID == second.info().ID {
		t.Fatal("distinct physical connections reused a local ID")
	}
	a.stop()
	if got, ok := b.connection("same-peer"); !ok || got.info().State != "bound" {
		t.Fatal("one owner's Stop affected another owner")
	}
}

type closeProbeConn struct {
	net.Conn
	closeProbe func()
}

func (c closeProbeConn) Close() error {
	c.closeProbe()
	return c.Conn.Close()
}

func TestPhase2SocketCloseRunsOutsideLocks(t *testing.T) {
	r := phase2Registry(t, bindLimits{}, false)
	socket, peer := net.Pipe()
	defer peer.Close()
	called := make(chan struct{}, 1)
	wrapped := closeProbeConn{socket, func() {
		r.mu.Lock()
		r.mu.Unlock()
		called <- struct{}{}
	}}
	e, err := r.begin(context.Background(), wrapped, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer e.releaseProducer()
	go e.finish(errClosed)
	phase2Receive(t, called)
	phase2Receive(t, e.done)
}

func TestPhase2ConcurrentLookupCloseAndStop(t *testing.T) {
	r := phase2Registry(t, bindLimits{}, false)
	conn := phase2Publish(t, phase2Entry(t, r), "peer")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_, _ = r.connection("peer")
				_ = conn.info()
				conn.close()
				r.stop()
			}
		}()
	}
	wg.Wait()
	phase2Counts(t, r, 0, 0, 0)
}
