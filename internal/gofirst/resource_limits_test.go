package gofirst

import (
	"errors"
	"testing"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// There are no transport goroutines here. Immutable shared storage exercises the
// full accounting limits without allocating an owner-sized payload per test.
func resourceEntries(t *testing.T, session SessionConfig, owner OwnerLimits, count int) []*bindEntry {
	t.Helper()
	settings, err := normalizeSettings(session, owner, WorkerConfig{}, ReconnectConfig{})
	if err != nil {
		t.Fatal(err)
	}
	r := &bindRegistry{messages: newMessageOwner(settings, Handlers{}, true)}
	entries := make([]*bindEntry, count)
	for i := range entries {
		entries[i] = wakeTestEntry(r)
	}
	return entries
}

func reserveQueueFrame(e *bindEntry, incoming bool, frame []byte) error {
	if incoming {
		return e.reserveIncomingLocked(int64(len(frame)))
	}
	if err := e.outputCapacityLocked(len(frame)-wire.HeaderSize, false, false, 0); err != nil {
		return err
	}
	e.acceptOutputLocked(&outgoingFrame{bytes: frame, queued: true})
	return nil
}

func releaseQueueFrame(e *bindEntry, incoming bool, size int) {
	if incoming {
		e.releaseIncomingLocked(int64(size), true)
		return
	}
	m := e.messages
	f := m.out[0]
	m.out[0] = nil
	m.out = m.out[1:]
	e.releaseOutputLocked(f, true)
}

func TestD020QueueBoundaries(t *testing.T) {
	const large = wire.MaxFrameSize
	for _, tc := range []struct {
		name, cause                                 string
		sessions, size, inPerSession, outPerSession int
	}{
		{"default", "session-frames", 1, 64, 256, 256},
		{"default", "owner-frames", 512, 64, 128, 128},
		{"default", "session-bytes", 1, large, 4, 4},
		{"default", "owner-bytes", 128, large, 2, 2},
		{"custom", "session-frames", 1, 64, 8, 10},
		{"custom", "owner-frames", 3, 64, 4, 5},
		{"custom", "session-bytes", 1, large, 2, 3},
		{"custom", "owner-bytes", 3, large, 1, 2},
	} {
		var session SessionConfig
		var owner OwnerLimits
		if tc.name == "custom" {
			session = SessionConfig{InboundQueueFrames: 8, OutboundQueueFrames: 10, InboundQueueBytes: 2 * large, OutboundQueueBytes: 3 * large}
			owner = OwnerLimits{InboundQueueFrames: 12, OutboundQueueFrames: 15, InboundQueueBytes: 3 * large, OutboundQueueBytes: 6 * large}
		}
		t.Run(tc.name+"/in/"+tc.cause, func(t *testing.T) {
			checkQueueLimit(t, resourceEntries(t, session, owner, tc.sessions), true, tc.size, tc.inPerSession, tc.cause)
		})
		t.Run(tc.name+"/out/"+tc.cause, func(t *testing.T) {
			checkQueueLimit(t, resourceEntries(t, session, owner, tc.sessions), false, tc.size, tc.outPerSession, tc.cause)
		})
	}
}

func checkQueueLimit(t *testing.T, entries []*bindEntry, incoming bool, size, perSession int, cause string) {
	t.Helper()
	check := func(stats Stats, want int) {
		t.Helper()
		n, b := stats.OutboundQueueFrames, stats.OutboundQueueBytes
		if incoming {
			n, b = stats.InboundQueueFrames, stats.InboundQueueBytes
		}
		if n != want || b != int64(want*size) || stats.ApplicationBytes != b {
			t.Fatalf("want %d frames of %d bytes: %+v", want, size, stats)
		}
	}
	frame := make([]byte, size)
	for _, e := range entries {
		for range perSession {
			if err := reserveQueueFrame(e, incoming, frame); err != nil {
				t.Fatal(err)
			}
		}
		check(e.messages.used, perSession)
	}
	target := entries[0]
	o := target.owner.messages
	count := len(entries) * perSession
	check(o.used, count)
	if err := reserveQueueFrame(target, incoming, frame[:wire.HeaderSize]); !errors.Is(err, ErrCapacity) {
		t.Fatalf("extra frame: %v", err)
	}
	check(o.used, count)
	check(target.messages.used, perSession)
	if incoming {
		phase3InboundCause(t, target.messages.used, cause, 1, 0, 0)
		phase3InboundCause(t, o.used, cause, 1, 0, 0)
	}
	releaseQueueFrame(target, incoming, size)
	check(o.used, count-1)
	if err := reserveQueueFrame(target, incoming, frame); err != nil {
		t.Fatalf("reuse: %v", err)
	}
	for _, e := range entries {
		for range perSession {
			releaseQueueFrame(e, incoming, size)
		}
		phase3AssertNoCredits(t, e.messages.used)
	}
	phase3AssertNoCredits(t, o.used)
}

func TestD020ApplicationBudget(t *testing.T) {
	const size = wire.MaxFrameSize
	for _, tc := range []struct {
		name             string
		session          SessionConfig
		owner            OwnerLimits
		sessions, frames int
	}{
		// With default queues, the 16 MiB session budget cannot be the first limit.
		{"session-default-budget", SessionConfig{OutboundQueueBytes: 20 * size}, OwnerLimits{}, 1, 16},
		{"owner-default", SessionConfig{}, OwnerLimits{}, 512, 1},
		{"session-custom", SessionConfig{ApplicationBytes: 2 * size}, OwnerLimits{}, 1, 2},
		{"owner-custom", SessionConfig{}, OwnerLimits{ApplicationBytes: 3 * size}, 3, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := resourceEntries(t, tc.session, tc.owner, tc.sessions)
			frame := make([]byte, size)
			writing := make([]*outgoingFrame, tc.sessions)
			for i, e := range entries {
				for range tc.frames {
					if err := reserveQueueFrame(e, false, frame); err != nil {
						t.Fatal(err)
					}
				}
				// One in-flight write per session consumes application bytes, not queue space.
				writing[i] = e.messages.out[0]
				e.messages.out = e.messages.out[1:]
				e.releaseOutputLocked(writing[i], false)
			}
			target := entries[0]
			o := target.owner.messages
			if o.used.ApplicationBytes != int64(size*tc.frames*tc.sessions) || target.messages.used.ApplicationBytes != int64(size*tc.frames) {
				t.Fatalf("application bytes: %+v / %+v", o.used, target.messages.used)
			}
			for _, incoming := range []bool{false, true} {
				if err := reserveQueueFrame(target, incoming, frame[:wire.HeaderSize]); !errors.Is(err, ErrCapacity) {
					t.Fatalf("incoming=%t: %v", incoming, err)
				}
			}
			for i, e := range entries {
				e.releaseOutputLocked(writing[i], true)
				for len(e.messages.out) > 0 {
					releaseQueueFrame(e, false, size)
				}
				phase3AssertNoCredits(t, e.messages.used)
			}
			phase3AssertNoCredits(t, o.used)
		})
	}
}
