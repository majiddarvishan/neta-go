package gofirst

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func TestD020RequestBudgets(t *testing.T) {
	const frame = wire.MaxFrameSize
	for _, tc := range []struct {
		name                                  string
		session                               SessionConfig
		owner                                 OwnerLimits
		pendingSessions, pendingPerSession    int
		responseSessions, responsesPerSession int
	}{
		{"default", SessionConfig{}, OwnerLimits{}, 128, 256, 16, 32},
		{"custom", SessionConfig{Pending: 6, AsyncSlots: 6, ResponseBytes: 2 * frame}, OwnerLimits{Pending: 9, AsyncSlots: 9, ResponseBytes: 3 * frame}, 3, 3, 3, 1},
	} {
		cfg, err := normalizeSettings(tc.session, tc.owner, WorkerConfig{}, ReconnectConfig{})
		if err != nil {
			t.Fatal(err)
		}
		t.Run(tc.name+"/session/pending", func(t *testing.T) { checkRequestBudget(t, cfg, 1, cfg.session.Pending, true) })
		t.Run(tc.name+"/owner/pending", func(t *testing.T) { checkRequestBudget(t, cfg, tc.pendingSessions, tc.pendingPerSession, true) })
		t.Run(tc.name+"/session/bytes", func(t *testing.T) { checkRequestBudget(t, cfg, 1, int(cfg.session.ResponseBytes/frame), false) })
		t.Run(tc.name+"/owner/bytes", func(t *testing.T) { checkRequestBudget(t, cfg, tc.responseSessions, tc.responsesPerSession, false) })
	}
}

func checkRequestBudget(t *testing.T, cfg runtimeSettings, sessions, perSession int, pending bool) {
	t.Helper()
	r := wakeTestRegistry(t)
	r.messages = newMessageOwner(cfg, Handlers{}, true)
	defer r.stop()
	gate, release := phase4ConcurrencyGate(t)
	defer release()
	first, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan error, 1)
	var callbacks atomic.Int32
	done := func(Response, error) { callbacks.Add(1) }
	var opts []RequestOption
	maxBody := wire.MaxBodySize
	if pending {
		// Default full-frame reservations run out before the pending count.
		maxBody = 1
		opts = []RequestOption{WithMaxResponseBytes(maxBody)}
	}
	entries := make([]*bindEntry, sessions)
	for i := range entries {
		e := phase2Entry(t, r)
		entries[i] = e
		conn := Connection{phase2Publish(t, e, fmt.Sprint(i))}
		for j := range perSession {
			ctx, callback := context.Background(), done
			if i == 0 && j == 0 {
				ctx = first
				callback = func(_ Response, err error) { callbacks.Add(1); entered <- err; <-gate }
			}
			if err := conn.RequestAsync(ctx, nil, callback, opts...); err != nil {
				t.Fatalf("session %d request %d: %v", i, j, err)
			}
			// Model a finished write without a response. No reader, writer or timer
			// runs on these entries; admission and result delivery use real paths.
			e.mu.Lock()
			r.mu.Lock()
			f := e.messages.out[0]
			e.messages.out = nil
			e.releaseOutputLocked(f, true)
			r.mu.Unlock()
			e.mu.Unlock()
		}
	}
	target := entries[0]
	conn := Connection{connection{target.handle}}
	total := sessions * perSession
	check := func(completed int) {
		t.Helper()
		for _, level := range []struct {
			stats Stats
			slots int
		}{{ownerStats(r), total}, {conn.Stats(), perSession}} {
			s := level.stats
			open := level.slots - completed
			if s.Pending != open || s.AsyncSlots != level.slots || s.ResponseBytes != int64(open)*int64(maxBody+wire.HeaderSize) ||
				s.ApplicationBytes != 0 || s.OutboundQueueFrames != 0 || s.OutboundQueueBytes != 0 {
				t.Fatalf("wrong budget: %+v", s)
			}
		}
	}
	// Sync consumes no delivery slot, isolating Pending or ResponseBytes.
	syncCapacity := func() error {
		target.mu.Lock()
		defer target.mu.Unlock()
		r.mu.Lock()
		defer r.mu.Unlock()
		return target.outputCapacityLocked(0, true, false, maxBody)
	}
	check(0)
	if err := syncCapacity(); !errors.Is(err, ErrCapacity) {
		t.Fatalf("Sync at limit: %v", err)
	}
	phase3AssertRequestError(t, conn.RequestAsync(context.Background(), nil, done, opts...), ErrCapacity, NotSent)
	check(0)
	cancel()
	phase3AssertRequestError(t, phase2Receive(t, entered), context.Canceled, Unknown)
	check(1)
	if err := syncCapacity(); err != nil {
		t.Fatalf("Sync after settlement: %v", err)
	}
	if pending {
		phase3AssertRequestError(t, conn.RequestAsync(context.Background(), nil, done, opts...), ErrCapacity, NotSent)
		check(1)
	}
	release()
	phase2AwaitRegistry(t, r, func() bool { return r.messages.used.AsyncSlots == total-1 })
	if err := conn.RequestAsync(context.Background(), nil, done, opts...); err != nil {
		t.Fatalf("reuse: %v", err)
	}
	r.stop()
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if err := r.waitQuiescent(ctx); err != nil {
		t.Fatal(err)
	}
	if int(callbacks.Load()) != total+1 {
		t.Fatalf("callbacks: %d want %d", callbacks.Load(), total+1)
	}
	phase3AssertNoCredits(t, ownerStats(r))
	for _, e := range entries {
		phase3AssertNoCredits(t, e.messages.used)
	}
}

func TestD020CallbackAndWriterRetention(t *testing.T) {
	for _, tc := range []struct {
		name, cause  string
		queued, size int
		session      SessionConfig
	}{
		{"default/frames", "session-frames", 256, 64, SessionConfig{}},
		{"default/bytes", "session-bytes", 4, wire.MaxFrameSize, SessionConfig{}},
		{"custom/frames", "session-frames", 3, 64, SessionConfig{InboundQueueFrames: 3, OutboundQueueFrames: 3}},
		{"custom/bytes", "session-bytes", 1, wire.MaxFrameSize, SessionConfig{InboundQueueBytes: wire.MaxFrameSize, OutboundQueueBytes: wire.MaxFrameSize}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entered := make(chan uint32, tc.queued+1)
			gate, release := phase4ConcurrencyGate(t)
			defer release()
			client, conn, peer := phase4ConcurrencyClient(t, ClientConfig{
				Session: tc.session, BusyAgreed: true,
				Handlers: Handlers{OnRequest: func(req IncomingRequest) { entered <- req.Sequence; <-gate }},
			})
			r := client.owner.connector.owner
			p := &phase3InboundPeer{raw: peer, phase3InboundBound: phase3InboundBound{conn: conn}}
			payload := make([]byte, tc.size-wire.HeaderSize)
			phase4OwnershipInput(t, peer, 1, payload)
			if phase2Receive(t, entered) != 1 {
				t.Fatal("wrong first request")
			}
			if err := conn.SendOneWay(payload); err != nil {
				t.Fatal(err)
			}
			// net.Pipe keeps the writer in-flight until the peer starts reading.
			phase2AwaitRegistry(t, r, func() bool { return r.messages.used.OutboundQueueFrames == 0 })
			for i := range tc.queued {
				phase4OwnershipInput(t, peer, uint32(i+2), payload)
				if err := conn.SendOneWay(payload); err != nil {
					t.Fatal(err)
				}
			}
			if err := conn.SendOneWay(nil); !errors.Is(err, ErrCapacity) {
				t.Fatalf("extra outbound frame: %v", err)
			}
			phase4OwnershipInput(t, peer, 999, nil)
			phase3InboundReadBarrier(t, p)
			for _, s := range []Stats{client.Stats(), conn.Stats()} {
				phase3InboundCause(t, s, tc.cause, 1, 0, 0)
				queued := int64(tc.queued * tc.size)
				if s.InboundQueueFrames != tc.queued || s.OutboundQueueFrames != tc.queued ||
					s.InboundQueueBytes != queued || s.OutboundQueueBytes != queued || s.ApplicationBytes != 2*queued+2*int64(tc.size) {
					t.Fatalf("queue and live buffers: %+v", s)
				}
			}
			for i := range tc.queued + 1 {
				if f := phase3ReadWriteFrame(t, peer); f.Header.Command != wire.CommandStreamRequest || len(f.Body) != len(payload) {
					t.Fatal(f.Header)
				}
				if i == 0 {
					phase3InboundBusy(t, p, 999)
				}
			}
			phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == int64((tc.queued+1)*tc.size) })
			release()
			for i := range tc.queued {
				if got := phase2Receive(t, entered); got != uint32(i+2) {
					t.Fatalf("sequence %d", got)
				}
			}
			phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 })
			phase3AssertNoCredits(t, client.Stats())
			phase3AssertNoCredits(t, conn.Stats())
		})
	}
}
