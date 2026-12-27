package gofirst

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// Rows 302/306: only the named resource is exhausted. Holding OnBound keeps
// requests in the admission queue without relying on callback scheduling.
func TestPhase3InboundFrameSaturation(t *testing.T) {
	for _, version := range []ProtocolVersion{ProtocolV1, ProtocolV2} {
		for _, level := range []string{"session", "owner"} {
			t.Run(fmt.Sprintf("V%d/%s", version, level), func(t *testing.T) {
				cfg := ServerConfig{BusyPeers: map[string]bool{"a": true, "b": true, "target": true},
					Session: SessionConfig{InboundQueueFrames: 1}, OwnerLimits: OwnerLimits{InboundQueueFrames: 8}}
				if level == "owner" {
					cfg.Session.InboundQueueFrames = 8
					cfg.OwnerLimits.InboundQueueFrames = 2
				}
				r := newPhase3InboundRig(t, cfg)
				a := r.peer(t, version, "a")
				phase3InboundRequest(t, a, 11, 64)
				target := a
				fillers := []*phase3InboundPeer{a}
				if level == "owner" {
					b := r.peer(t, version, "b")
					phase3InboundRequest(t, b, 12, 64)
					fillers = append(fillers, b)
					target = r.peer(t, version, "target")
				}
				before := phase3InboundAwait(t, r.server.owner.owner, r.server.Stats, func(s Stats) bool { return s.InboundQueueFrames == len(fillers) })
				if before.InboundQueueBytes != int64(64*len(fillers)) {
					t.Fatalf("unexpected byte accounting before count saturation: %+v", before)
				}
				id := target.conn.Info().ID
				phase3InboundRequest(t, target, 101, 64)
				phase3InboundBusy(t, target, 101)
				phase3InboundAwait(t, r.server.owner.owner, r.server.Stats, func(s Stats) bool { return s.BusySent == 1 })
				phase3InboundCause(t, target.conn.Stats(), level+"-frames", 1, 1, 0)
				phase3InboundCause(t, r.server.Stats(), level+"-frames", 1, 1, 0)
				if level == "owner" {
					for _, p := range fillers {
						phase3InboundCause(t, p.conn.Stats(), "", 0, 0, 0)
					}
				}
				phase3InboundControl(t, target, 501)
				for i, p := range fillers {
					p.release()
					phase3InboundEcho(t, p, uint32(11+i))
				}
				target.release()
				phase3InboundEmpty(t, r)
				phase3InboundRequest(t, target, 102, 64)
				phase3InboundEcho(t, target, 102)
				phase3InboundEmpty(t, r)
				if got, ok := r.server.Connection(target.name); !ok || got.Info().ID != id {
					t.Fatal("congestion replaced or closed the agreed session")
				}
				sequences := []uint32{11, 102}
				if level == "owner" {
					sequences = append(sequences, 12)
				}
				phase3InboundDelivered(t, r, sequences...)
			})
		}
	}
}

func TestPhase3InboundByteSaturationBoundedDiscardAndBoundary(t *testing.T) {
	const free = 64 << 10
	for _, version := range []ProtocolVersion{ProtocolV1, ProtocolV2} {
		for _, level := range []string{"session", "owner"} {
			for _, drop := range []bool{false, true} {
				t.Run(fmt.Sprintf("V%d/%s/drop=%v", version, level, drop), func(t *testing.T) {
					cfg := ServerConfig{BusyPeers: map[string]bool{"filler": true, "target": true},
						Session:     SessionConfig{InboundQueueFrames: 8, InboundQueueBytes: wire.MaxFrameSize, BusySlots: 1},
						OwnerLimits: OwnerLimits{InboundQueueFrames: 32, InboundQueueBytes: 4 * wire.MaxFrameSize, BusySlots: 8}}
					if level == "owner" {
						cfg.OwnerLimits.InboundQueueBytes = wire.MaxFrameSize
					}
					r := newPhase3InboundRig(t, cfg)
					filler := r.peer(t, version, "filler")
					phase3InboundRequest(t, filler, 11, wire.MaxFrameSize-free)
					target := filler
					if level == "owner" {
						target = r.peer(t, version, "target")
					}
					phase3InboundAwait(t, r.server.owner.owner, r.server.Stats, func(s Stats) bool { return s.InboundQueueBytes == wire.MaxFrameSize-free })
					// A real outbound request is completed by the frame immediately
					// following the discarded body, even while OnBound is blocked.
					type result struct {
						response Response
						err      error
					}
					completed := make(chan result, 1)
					if err := target.conn.RequestAsync(context.Background(), []byte("pending"), func(response Response, err error) { completed <- result{response, err} }, WithMaxResponseBytes(32)); err != nil {
						t.Fatal(err)
					}
					outbound := phase3InboundFrame(t, target.raw)
					if outbound.Header.Command != wire.CommandStreamRequest {
						t.Fatalf("outbound pending request = %+v", outbound.Header)
					}
					phase3InboundReceive(t, target.obs.writes)
					count := uint64(1)
					if drop {
						phase3InboundRequest(t, target, 100, free+1)
						h := phase3InboundReceive(t, target.obs.writes)
						if h.Status != 0xfe || h.Sequence != 100 {
							t.Fatalf("expected blocked Busy write, got %+v", h)
						}
						count++ // The in-progress Busy retains the only session slot.
					}
					rejected, err := wire.EncodeStreamRequest(101, make([]byte, free+1-wire.HeaderSize))
					if err != nil {
						t.Fatal(err)
					}
					response, err := wire.EncodeStreamResponse(outbound.Header.Sequence, wire.StatusOK, []byte("aligned"))
					if err != nil {
						t.Fatal(err)
					}
					target.obs.measureRead.Store(true)
					// Irregular fragments force repeated small discard reads. The
					// last write also carries the next valid frame's entire body.
					phase3InboundWrite(t, target.raw, rejected[:wire.HeaderSize])
					body := rejected[wire.HeaderSize:]
					for len(body) > 8191 {
						phase3InboundWrite(t, target.raw, body[:8191])
						body = body[8191:]
					}
					phase3InboundWrite(t, target.raw, append(body, response...))
					got := phase3InboundReceive(t, completed)
					target.obs.measureRead.Store(false)
					if got.err != nil || string(got.response.Payload) != "aligned" || got.response.Sequence != outbound.Header.Sequence {
						t.Fatalf("frame after rejected body lost alignment: response=%+v err=%v", got.response, got.err)
					}
					if max := target.obs.largestRead.Load(); max > 4096 || max == 0 {
						t.Fatalf("rejected body Read buffer = %d, want bounded <=4096, body=%d", max, free+1-wire.HeaderSize)
					}
					if drop {
						phase3InboundAwait(t, r.server.owner.owner, target.conn.Stats, func(s Stats) bool { return s.BusyDropped == 1 })
						phase3InboundCause(t, target.conn.Stats(), level+"-bytes", count, 0, 1)
						phase3InboundBusy(t, target, 100)
					} else {
						phase3InboundBusy(t, target, 101)
					}
					phase3InboundAwait(t, r.server.owner.owner, target.conn.Stats, func(s Stats) bool { return s.BusySent == 1 })
					dropped := uint64(0)
					if drop {
						dropped = 1
					}
					phase3InboundCause(t, target.conn.Stats(), level+"-bytes", count, 1, dropped)
					phase3InboundCause(t, r.server.Stats(), level+"-bytes", count, 1, dropped)
					phase3InboundControl(t, target, 501) // No deferred Busy for 101.
					phase3InboundRequest(t, target, 102, free)
					phase3InboundAwait(t, r.server.owner.owner, r.server.Stats, func(s Stats) bool { return s.InboundQueueBytes == wire.MaxFrameSize && s.InboundQueueFrames == 2 })
					phase3InboundCause(t, target.conn.Stats(), level+"-bytes", count, 1, dropped)
					filler.release()
					phase3InboundEcho(t, filler, 11)
					target.release()
					phase3InboundEcho(t, target, 102)
					phase3InboundEmpty(t, r)
					phase3InboundRequest(t, target, 103, wire.MaxFrameSize)
					phase3InboundEcho(t, target, 103)
					phase3InboundEmpty(t, r)
					phase3InboundDelivered(t, r, 11, 102, 103)
				})
			}
		}
	}
}

// Row 302/D-012: Busy reservation is independent of normal output, and its
// session and owner quotas are tested separately while the other quota is free.
func TestPhase3InboundBusyQuotaIsolation(t *testing.T) {
	for _, quota := range []string{"session", "owner"} {
		t.Run(quota, func(t *testing.T) {
			cfg := ServerConfig{BusyPeers: map[string]bool{"a": true, "b": true},
				Session:     SessionConfig{InboundQueueFrames: 1, OutboundQueueFrames: 1, BusySlots: 1},
				OwnerLimits: OwnerLimits{InboundQueueFrames: 8, OutboundQueueFrames: 8, BusySlots: 8}}
			if quota == "owner" {
				cfg.Session.BusySlots, cfg.OwnerLimits.BusySlots = 8, 1
			}
			r := newPhase3InboundRig(t, cfg)
			a, b := r.peer(t, ProtocolV2, "a"), r.peer(t, ProtocolV2, "b")
			phase3InboundRequest(t, a, 11, 64)
			phase3InboundRequest(t, b, 12, 64)
			phase3InboundAwait(t, r.server.owner.owner, r.server.Stats, func(s Stats) bool { return s.InboundQueueFrames == 2 })
			if err := a.conn.SendOneWay([]byte("writing")); err != nil {
				t.Fatal(err)
			}
			h := phase3InboundReceive(t, a.obs.writes)
			if h.Command != wire.CommandStreamRequest {
				t.Fatalf("writer barrier = %+v", h)
			}
			if err := a.conn.SendOneWay([]byte("queued")); err != nil {
				t.Fatal(err)
			}
			if err := a.conn.SendOneWay([]byte("must reject")); !errors.Is(err, ErrCapacity) {
				t.Fatalf("normal queue not full: %v", err)
			}
			phase3InboundRequest(t, a, 101, 64)
			phase3InboundReadBarrier(t, a)
			dropPeer := a
			if quota == "owner" {
				dropPeer = b
			}
			phase3InboundRequest(t, dropPeer, 102, 64)
			phase3InboundReadBarrier(t, dropPeer)
			phase3InboundAwait(t, r.server.owner.owner, r.server.Stats, func(s Stats) bool { return s.BusyDropped == 1 })
			phase3InboundCause(t, r.server.Stats(), "session-frames", 2, 0, 1)
			if a.conn.Stats().OutboundQueueFrames != 1 {
				t.Fatal("Busy consumed or evicted the full normal output queue")
			}
			if quota == "session" {
				// The owner's quota still has room for a different session.
				phase3InboundRequest(t, b, 103, 64)
				phase3InboundBusy(t, b, 103)
				phase3InboundAwait(t, r.server.owner.owner, b.conn.Stats, func(s Stats) bool { return s.BusySent == 1 })
				phase3InboundCause(t, b.conn.Stats(), "session-frames", 1, 1, 0)
			} else {
				phase3InboundCause(t, b.conn.Stats(), "session-frames", 1, 0, 1)
				phase3InboundControl(t, b, 501) // Full Busy owner quota does not block controls.
			}
			f := phase3InboundFrame(t, a.raw)
			if string(f.Body) != "writing" {
				t.Fatalf("first normal output = %q", f.Body)
			}
			phase3InboundBusy(t, a, 101)
			f = phase3InboundFrame(t, a.raw)
			if f.Header.Command != wire.CommandStreamRequest || string(f.Body) != "queued" {
				t.Fatalf("queued normal output = %+v %q", f.Header, f.Body)
			}
			phase3InboundAwait(t, r.server.owner.owner, a.conn.Stats, func(s Stats) bool { return s.BusySent == 1 })
			phase3InboundControl(t, dropPeer, 502)
			if quota == "session" {
				phase3InboundCause(t, a.conn.Stats(), "session-frames", 2, 1, 1)
				phase3InboundCause(t, r.server.Stats(), "session-frames", 3, 2, 1)
			} else {
				phase3InboundCause(t, a.conn.Stats(), "session-frames", 1, 1, 0)
				phase3InboundCause(t, r.server.Stats(), "session-frames", 2, 1, 1)
			}
			// Completing the previous write returns the same session/owner Busy
			// credit; the dropped request itself must never be replayed.
			phase3InboundRequest(t, dropPeer, 104, 64)
			phase3InboundBusy(t, dropPeer, 104)
			wantSent := uint64(1)
			if quota == "session" {
				wantSent = 2
			}
			phase3InboundAwait(t, r.server.owner.owner, dropPeer.conn.Stats, func(s Stats) bool { return s.BusySent == wantSent })
			if quota == "session" {
				phase3InboundCause(t, r.server.Stats(), "session-frames", 4, 3, 1)
			} else {
				phase3InboundCause(t, r.server.Stats(), "session-frames", 3, 2, 1)
			}
			a.release()
			b.release()
			phase3InboundEcho(t, a, 11)
			phase3InboundEcho(t, b, 12)
			phase3InboundEmpty(t, r)
			phase3InboundRequest(t, dropPeer, 105, 64)
			phase3InboundEcho(t, dropPeer, 105)
			phase3InboundEmpty(t, r)
			phase3InboundDelivered(t, r, 11, 12, 105)
		})
	}
}

func TestPhase3BusyCloseReturnsQueuedAndInflightCredits(t *testing.T) {
	for _, bound := range []string{"slots", "session-control-bytes", "owner-control-bytes"} {
		t.Run(bound, func(t *testing.T) {
			cfg := ServerConfig{BusyPeers: map[string]bool{"peer": true}, Session: SessionConfig{InboundQueueFrames: 1, BusySlots: 8}, OwnerLimits: OwnerLimits{BusySlots: 8}}
			switch bound {
			case "slots":
				cfg.Session.BusySlots = 2
			case "session-control-bytes":
				cfg.Session.ControlBytes = 20
			case "owner-control-bytes":
				cfg.OwnerLimits.ControlBytes = 20
			}
			rig := newPhase3InboundRig(t, cfg)
			p := rig.peer(t, ProtocolV2, "peer")
			phase3InboundRequest(t, p, 11, 64)
			phase3InboundAwait(t, rig.server.owner.owner, rig.server.Stats, func(s Stats) bool { return s.InboundQueueFrames == 1 })
			phase3InboundRequest(t, p, 101, 64)
			if h := phase3InboundReceive(t, p.obs.writes); h.Sequence != 101 || h.Status != 0xfe {
				t.Fatalf("missing in-flight Busy: %+v", h)
			}
			phase3InboundRequest(t, p, 102, 64)
			phase3InboundReadBarrier(t, p)
			phase3InboundRequest(t, p, 103, 64)
			phase3InboundReadBarrier(t, p)
			phase3InboundCause(t, p.conn.Stats(), "session-frames", 3, 0, 1)
			r := rig.server.owner.owner
			e, _ := selectedEntry(p.conn.conn, false)
			r.mu.Lock()
			if r.messages.busy != 2 || r.messages.controlBytes != 20 {
				t.Errorf("Busy credit exceeds configured bound: slots=%d bytes=%d", r.messages.busy, r.messages.controlBytes)
			}
			r.mu.Unlock()
			// Close must discard the queued ring entry, but not release the
			// in-flight entry twice when its blocked net.Pipe Write fails.
			p.conn.Close()
			phase2AwaitRegistry(t, r, func() bool { return r.writers == 0 && r.readers == 0 && r.timers == 0 })
			r.mu.Lock()
			if r.messages.busy != 0 || r.messages.controlBytes != 0 || e.messages.busyUsed != 0 || e.messages.controlBytes != 0 || e.messages.busy.count != 0 {
				t.Errorf("Busy Close leaked or double-released credit: owner=%d/%d session=%d/%d queued=%d", r.messages.busy, r.messages.controlBytes, e.messages.busyUsed, e.messages.controlBytes, e.messages.busy.count)
			}
			r.mu.Unlock()
			p.release()
			phase3InboundEmpty(t, rig)
			phase3InboundDelivered(t, rig, 11)
			fresh := rig.peer(t, ProtocolV2, "peer")
			phase3InboundRequest(t, fresh, 21, 64)
			phase3InboundRequest(t, fresh, 104, 64)
			phase3InboundBusy(t, fresh, 104)
			phase3InboundAwait(t, r, fresh.conn.Stats, func(s Stats) bool { return s.BusySent == 1 })
			phase3InboundCause(t, fresh.conn.Stats(), "session-frames", 1, 1, 0)
			fresh.release()
			phase3InboundEcho(t, fresh, 21)
			phase3InboundEmpty(t, rig)
			phase3InboundDelivered(t, rig, 21)
		})
	}
}

func TestPhase3InboundBusyAgreementPerPeerAndReconnect(t *testing.T) {
	for _, version := range []ProtocolVersion{ProtocolV1, ProtocolV2} {
		for _, reverse := range []bool{false, true} {
			for _, resource := range []string{"frames", "bytes"} {
				t.Run(fmt.Sprintf("V%d/reverse=%v/%s", version, reverse, resource), func(t *testing.T) {
					agreedName, unknownName := "a", "b"
					if reverse {
						agreedName, unknownName = unknownName, agreedName
					}
					cfg := ServerConfig{BusyPeers: map[string]bool{agreedName: true},
						Session:     SessionConfig{InboundQueueFrames: 8, InboundQueueBytes: wire.MaxFrameSize, BusySlots: 1},
						OwnerLimits: OwnerLimits{InboundQueueFrames: 1, InboundQueueBytes: 4 * wire.MaxFrameSize}}
					fillSize := 64
					if resource == "bytes" {
						cfg.OwnerLimits.InboundQueueFrames = 32
						cfg.OwnerLimits.InboundQueueBytes = wire.MaxFrameSize
						fillSize = wire.MaxFrameSize
					}
					r := newPhase3InboundRig(t, cfg)
					filler := r.peer(t, version, "filler")
					phase3InboundRequest(t, filler, 11, fillSize)
					phase3InboundAwait(t, r.server.owner.owner, r.server.Stats, func(s Stats) bool { return s.InboundQueueFrames == 1 })
					agreed := r.peer(t, version, agreedName)
					unknown := r.peer(t, version, unknownName)
					phase3InboundRequest(t, agreed, 101, 64)
					h := phase3InboundReceive(t, agreed.obs.writes)
					if h.Status != 0xfe || h.Sequence != 101 {
						t.Fatalf("expected the agreed peer's blocked Busy, got %+v", h)
					}
					phase3InboundRequest(t, agreed, 106, 64)
					phase3InboundReadBarrier(t, agreed)
					phase3InboundAwait(t, r.server.owner.owner, agreed.conn.Stats, func(s Stats) bool { return s.BusyDropped == 1 })
					phase3InboundCause(t, agreed.conn.Stats(), "owner-"+resource, 2, 0, 1)
					// With the agreed peer's Busy quota still occupied, the unknown
					// peer must close, not inherit the agreement or drop policy.
					phase3InboundUnknownCloses(t, r, unknown, 102)
					phase3InboundCause(t, unknown.conn.Stats(), "owner-"+resource, 1, 0, 0)
					phase3InboundBusy(t, agreed, 101)
					phase3InboundAwait(t, r.server.owner.owner, agreed.conn.Stats, func(s Stats) bool { return s.BusySent == 1 })
					phase3InboundCause(t, agreed.conn.Stats(), "owner-"+resource, 2, 1, 1)
					phase3InboundControl(t, agreed, 501)
					phase3InboundControl(t, filler, 502)
					unknown.release()
					unknownAgain := r.peer(t, version, unknownName)
					if unknownAgain.conn.Info().ID == unknown.conn.Info().ID {
						t.Fatal("reconnect reused a generation")
					}
					phase3InboundUnknownCloses(t, r, unknownAgain, 103)
					phase3InboundCause(t, unknownAgain.conn.Stats(), "owner-"+resource, 1, 0, 0)
					unknownAgain.release()
					agreed.conn.Close()
					phase3InboundAwait(t, r.server.owner.owner, r.server.Stats, func(s Stats) bool { return s.ActiveSessions == 1 })
					agreed.release()
					agreedAgain := r.peer(t, version, agreedName)
					if agreedAgain.conn.Info().ID == agreed.conn.Info().ID {
						t.Fatal("reconnect reused a generation")
					}
					phase3InboundRequest(t, agreedAgain, 104, 64)
					phase3InboundBusy(t, agreedAgain, 104)
					phase3InboundAwait(t, r.server.owner.owner, agreedAgain.conn.Stats, func(s Stats) bool { return s.BusySent == 1 })
					phase3InboundCause(t, agreedAgain.conn.Stats(), "owner-"+resource, 1, 1, 0)
					phase3InboundCause(t, r.server.Stats(), "owner-"+resource, 5, 2, 1)
					phase3InboundCause(t, filler.conn.Stats(), "", 0, 0, 0)
					filler.release()
					agreedAgain.release()
					phase3InboundEcho(t, filler, 11)
					phase3InboundEmpty(t, r)
					phase3InboundRequest(t, agreedAgain, 105, 64)
					phase3InboundEcho(t, agreedAgain, 105)
					phase3InboundEmpty(t, r)
					phase3InboundDelivered(t, r, 11, 105)
				})
			}
		}
	}
}

func phase3InboundUnknownCloses(t *testing.T, r *phase3InboundRig, p *phase3InboundPeer, sequence uint32) {
	t.Helper()
	frame, err := wire.EncodeStreamRequest(sequence, make([]byte, 54))
	if err != nil {
		t.Fatal(err)
	}
	// No body is needed: without agreement, rejection closes immediately.
	phase3InboundWrite(t, p.raw, frame[:wire.HeaderSize])
	var one [1]byte
	if n, err := p.raw.Read(one[:]); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("unknown peer received output instead of EOF: n=%d byte=%x err=%v", n, one, err)
	}
	phase3InboundAwait(t, r.server.owner.owner, p.conn.Stats, func(s Stats) bool { return s.LastCloseCause != nil })
	if !errors.Is(p.conn.Stats().LastCloseCause, ErrCapacity) {
		t.Fatalf("wrong no-agreement close cause: %v", p.conn.Stats().LastCloseCause)
	}
	if _, ok := r.server.Connection(p.name); ok {
		t.Fatal("offending unknown session remained published")
	}
}

// Both levels are exhausted at once: each rejection still has exactly one
// cause. Do not prescribe which level wins; require the same controlled state
// to select the same cause, independently of the two Busy send outcomes.
func TestPhase3InboundSimultaneousLimitsSingleCause(t *testing.T) {
	for _, version := range []ProtocolVersion{ProtocolV1, ProtocolV2} {
		for _, resource := range []string{"frames", "bytes"} {
			t.Run(fmt.Sprintf("V%d/%s", version, resource), func(t *testing.T) {
				cfg := ServerConfig{BusyPeers: map[string]bool{"peer": true},
					Session:     SessionConfig{InboundQueueFrames: 1, InboundQueueBytes: wire.MaxFrameSize},
					OwnerLimits: OwnerLimits{InboundQueueFrames: 1, InboundQueueBytes: wire.MaxFrameSize}}
				fillSize := 64
				if resource == "bytes" {
					cfg.Session.InboundQueueFrames, cfg.OwnerLimits.InboundQueueFrames = 8, 8
					fillSize = wire.MaxFrameSize
				}
				r := newPhase3InboundRig(t, cfg)
				p := r.peer(t, version, "peer")
				phase3InboundRequest(t, p, 11, fillSize)
				phase3InboundAwait(t, r.server.owner.owner, r.server.Stats, func(s Stats) bool { return s.InboundQueueBytes == int64(fillSize) })
				phase3InboundRequest(t, p, 101, 64)
				phase3InboundBusy(t, p, 101)
				first := phase3InboundAwait(t, r.server.owner.owner, p.conn.Stats, func(s Stats) bool { return s.BusySent == 1 })
				cause := "owner-" + resource
				if resource == "frames" && first.SessionQueueFull == 1 || resource == "bytes" && first.SessionQueueBytesFull == 1 {
					cause = "session-" + resource
				}
				phase3InboundCause(t, first, cause, 1, 1, 0)
				phase3InboundRequest(t, p, 102, 64)
				phase3InboundBusy(t, p, 102)
				phase3InboundAwait(t, r.server.owner.owner, p.conn.Stats, func(s Stats) bool { return s.BusySent == 2 })
				phase3InboundCause(t, p.conn.Stats(), cause, 2, 2, 0)
				phase3InboundCause(t, r.server.Stats(), cause, 2, 2, 0)
				p.release()
				phase3InboundEcho(t, p, 11)
				phase3InboundEmpty(t, r)
				phase3InboundRequest(t, p, 103, 64)
				phase3InboundEcho(t, p, 103)
				phase3InboundEmpty(t, r)
				phase3InboundDelivered(t, r, 11, 103)
			})
		}
	}
}

func TestPhase3InboundClientBusyAgreement(t *testing.T) {
	for _, version := range []ProtocolVersion{ProtocolV1, ProtocolV2} {
		for _, agreed := range []bool{false, true} {
			t.Run(fmt.Sprintf("V%d/agreed=%v", version, agreed), func(t *testing.T) {
				gate := make(chan struct{})
				release := sync.OnceFunc(func() { close(gate) })
				defer release()
				bound, delivered := make(chan Connection, 2), make(chan uint32, 8)
				dials := make(chan net.Conn, 2)
				zero := time.Duration(0)
				client, err := NewClient(ClientConfig{Address: "pipe:1", SystemID: "client", Version: version, BusyAgreed: agreed,
					DialContext: func(context.Context, string, string) (net.Conn, error) { return <-dials, nil },
					Session:     SessionConfig{InboundQueueFrames: 1, EnquireIdle: &zero}, OwnerLimits: OwnerLimits{InboundQueueFrames: 8},
					Handlers: Handlers{OnBound: func(c Connection) { bound <- c; <-gate }, OnRequest: func(req IncomingRequest) {
						delivered <- req.Sequence
						_ = req.Reply([]byte(fmt.Sprint(req.Sequence)), StatusOK)
					}}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					release()
					client.owner.shutdown()
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					if err := client.WaitCallbacks(ctx); err != nil {
						t.Error(err)
					}
					for {
						select {
						case sequence := <-delivered:
							if sequence == 101 {
								t.Error("rejected request reached Client application")
							}
						default:
							return
						}
					}
				})
				socket, raw := net.Pipe()
				defer raw.Close()
				if err := raw.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
					t.Fatal(err)
				}
				dials <- socket
				connected := make(chan error, 1)
				go func() { connected <- client.Connect(context.Background()) }()
				if err := phase2AnswerClient(raw, version, wire.BindBiDirectional); err != nil {
					t.Fatal(err)
				}
				if err := phase3InboundReceive(t, connected); err != nil {
					t.Fatal(err)
				}
				conn := phase3InboundReceive(t, bound)
				p := &phase3InboundPeer{raw: raw, phase3InboundBound: phase3InboundBound{conn: conn, release: release}}
				phase3InboundRequest(t, p, 11, 64)
				phase3InboundAwait(t, client.owner.connector.owner, client.Stats, func(s Stats) bool { return s.InboundQueueFrames == 1 })
				if agreed {
					phase3InboundRequest(t, p, 101, 64)
					phase3InboundBusy(t, p, 101)
					phase3InboundAwait(t, client.owner.connector.owner, client.Stats, func(s Stats) bool { return s.BusySent == 1 })
					phase3InboundCause(t, conn.Stats(), "session-frames", 1, 1, 0)
					phase3InboundControl(t, p, 501)
					release()
					phase3InboundEcho(t, p, 11)
					phase3InboundRequest(t, p, 102, 64)
					phase3InboundEcho(t, p, 102)
					if phase3InboundReceive(t, delivered) != 11 || phase3InboundReceive(t, delivered) != 102 {
						t.Fatal("wrong Client application delivery")
					}
				} else {
					frame, err := wire.EncodeStreamRequest(101, make([]byte, 54))
					if err != nil {
						t.Fatal(err)
					}
					phase3InboundWrite(t, raw, frame[:wire.HeaderSize])
					var one [1]byte
					if n, err := raw.Read(one[:]); n != 0 || !errors.Is(err, io.EOF) {
						t.Fatalf("Client without agreement sent output: n=%d err=%v", n, err)
					}
					phase3InboundAwait(t, client.owner.connector.owner, conn.Stats, func(s Stats) bool { return s.LastCloseCause != nil })
					phase3InboundCause(t, conn.Stats(), "session-frames", 1, 0, 0)
					if !errors.Is(conn.Stats().LastCloseCause, ErrCapacity) {
						t.Fatalf("close cause: %v", conn.Stats().LastCloseCause)
					}
					release()
				}
			})
		}
	}
}
