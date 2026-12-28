package gofirst

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// 403: saturate one group at a time; the other two must still make progress.
func TestPhase4ConcurrencyWorkerIsolationRetirement(t *testing.T) {
	for _, group := range []string{"application", "completion", "lifecycle"} {
		t.Run(group, func(t *testing.T) {
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			appEntered := make(chan uint32, 8)
			lifeEntered := make(chan struct{}, 8)
			completionEntered := make(chan struct{}, 8)
			idle := 20 * time.Millisecond
			server, connect := phase4ConcurrencyServer(t, ServerConfig{Workers: WorkerConfig{Application: 1, Completion: 1, Lifecycle: 1, IdleTimeout: &idle}, Handlers: Handlers{
				OnRequest: func(req IncomingRequest) {
					appEntered <- req.Sequence
					if group == "application" {
						<-gate
					}
					_ = req.Reply([]byte("reply"), StatusOK)
				},
				OnClose: func(ConnectionInfo, error) {
					lifeEntered <- struct{}{}
					if group == "lifecycle" {
						<-gate
					}
				},
			}})
			t.Cleanup(release)
			conn, peer := connect("primary")
			doomed, doomedPeer := connect("doomed")
			startApp := func() {
				f, _ := wire.EncodeStreamRequest(800, []byte("inbound"))
				phase3InboundWrite(t, peer, f)
				phase3InboundReceive(t, appEntered)
			}
			startCompletion := func(block bool) {
				phase4ConcurrencyAsync(t, conn, context.Background(), func(Response, error) {
					completionEntered <- struct{}{}
					if block {
						<-gate
					}
				})
				f := phase3ReadWriteFrame(t, peer)
				phase4ConcurrencyResponse(t, peer, f.Header.Sequence, "result")
				phase3InboundReceive(t, completionEntered)
			}
			closeOther := func() { doomed.Close(); _ = doomedPeer.Close(); phase3InboundReceive(t, lifeEntered) }
			switch group {
			case "application":
				startApp()
				startCompletion(false)
				closeOther()
				release()
				phase3ReadWriteFrame(t, peer)
			case "completion":
				startCompletion(true)
				startApp()
				phase3ReadWriteFrame(t, peer)
				closeOther()
				release()
			case "lifecycle":
				closeOther()
				startApp()
				phase3ReadWriteFrame(t, peer)
				startCompletion(false)
				release()
			}
			r := server.owner.owner
			phase2AwaitRegistry(t, r, func() bool {
				return r.applicationWorkers == 0 && r.lifecycleWorkers == 0 && r.messages.completionWorkers == 0 && r.messages.used.AsyncSlots == 0
			})
			startApp()
			phase3ReadWriteFrame(t, peer)
			startCompletion(false)
			conn.Close()
			phase3InboundReceive(t, lifeEntered)
			phase2AwaitRegistry(t, r, func() bool {
				return r.applicationWorkers == 0 && r.lifecycleWorkers == 0 && r.messages.completionWorkers == 0 && r.messages.used.AsyncSlots == 0
			})
		})
	}
}

// 425: OnBound gates only application delivery on its own session.
func TestPhase4ConcurrencyOnBoundBarrier(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role, func(t *testing.T) {
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			entered := make(chan struct{}, 1)
			delivered := make(chan uint32, 8)
			handlers := Handlers{OnBound: func(c Connection) {
				if c.Info().Peer.SystemID == "other" {
					return
				}
				entered <- struct{}{}
				<-gate
			}, OnRequest: func(req IncomingRequest) { delivered <- req.Sequence; _ = req.Reply([]byte("reply"), StatusOK) }}
			var conn Connection
			var peer net.Conn
			var registry *bindRegistry
			var stats func() Stats
			var other func(string) (Connection, net.Conn)
			if role == "client" {
				client, c, p := phase4ConcurrencyClient(t, ClientConfig{BusyAgreed: true, Session: SessionConfig{InboundQueueFrames: 2}, Workers: WorkerConfig{Application: 2}, Handlers: handlers})
				conn, peer, registry, stats = c, p, client.owner.connector.owner, client.Stats
			} else {
				server, connect := phase4ConcurrencyServer(t, ServerConfig{BusyPeers: map[string]bool{"primary": true, "other": true}, Session: SessionConfig{InboundQueueFrames: 2}, Workers: WorkerConfig{Application: 2}, Handlers: handlers})
				conn, peer = connect("primary")
				registry, stats, other = server.owner.owner, server.Stats, connect
			}
			t.Cleanup(release)
			phase3InboundReceive(t, entered)
			syncDone := make(chan requestResult, 1)
			go func() {
				response, err := conn.Request(context.Background(), []byte("sync"), WithMaxResponseBytes(16))
				syncDone <- requestResult{response, err}
			}()
			outbound := phase3ReadWriteFrame(t, peer)
			p := &phase3InboundPeer{raw: peer}
			for _, seq := range []uint32{901, 902, 903} {
				phase3InboundRequest(t, p, seq, wire.HeaderSize+1)
			}
			phase3InboundBusy(t, p, 903)
			phase3InboundAwait(t, registry, stats, func(s Stats) bool { return s.InboundQueueFrames == 2 && s.BusySent == 1 })
			select {
			case seq := <-delivered:
				t.Fatalf("OnRequest %d bypassed OnBound", seq)
			default:
			}
			phase4ConcurrencyResponse(t, peer, outbound.Header.Sequence, "sync-ok")
			if got := phase3InboundReceive(t, syncDone); got.err != nil || string(got.response.Payload) != "sync-ok" {
				t.Fatalf("Sync=%+v", got)
			}
			phase3InboundControl(t, p, 950)
			if other != nil {
				_, otherPeer := other("other")
				phase3InboundRequest(t, &phase3InboundPeer{raw: otherPeer}, 990, wire.HeaderSize+1)
				if seq := phase3InboundReceive(t, delivered); seq != 990 {
					t.Fatalf("other session delivery=%d", seq)
				}
				phase3ReadWriteFrame(t, otherPeer)
			}
			release()
			for _, want := range []uint32{901, 902} {
				if seq := phase3InboundReceive(t, delivered); seq != want {
					t.Fatalf("delivery=%d want=%d", seq, want)
				}
				f := phase3ReadWriteFrame(t, peer)
				if f.Header.Sequence != want {
					t.Fatal(f.Header)
				}
			}
			phase3InboundAwait(t, registry, stats, func(s Stats) bool { return s.InboundQueueFrames == 0 && s.ApplicationBytes == 0 })
			select {
			case seq := <-delivered:
				t.Fatalf("duplicate/rejected delivery %d", seq)
			default:
			}
		})
	}
}

func TestPhase4ConcurrencyOnBoundAbsentAndStop(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, stop := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stop=%t", role, stop), func(t *testing.T) {
				gate := make(chan struct{})
				release := sync.OnceFunc(func() { close(gate) })
				entered := make(chan struct{}, 1)
				delivered := make(chan uint32, 4)
				handlers := Handlers{OnRequest: func(req IncomingRequest) { delivered <- req.Sequence; _ = req.Reply(nil, StatusOK) }}
				if stop {
					handlers.OnBound = func(Connection) { entered <- struct{}{}; <-gate }
				}
				var peer net.Conn
				var stopOwner func(context.Context) error
				var wait func(context.Context) error
				if role == "client" {
					client, _, p := phase4ConcurrencyClient(t, ClientConfig{Handlers: handlers})
					peer, stopOwner, wait = p, client.Stop, client.WaitCallbacks
				} else {
					server, connect := phase4ConcurrencyServer(t, ServerConfig{Handlers: handlers})
					_, peer = connect("primary")
					stopOwner, wait = server.Stop, server.WaitCallbacks
				}
				t.Cleanup(release)
				if stop {
					phase3InboundReceive(t, entered)
				}
				phase3InboundRequest(t, &phase3InboundPeer{raw: peer}, 911, wire.HeaderSize+1)
				if !stop {
					if seq := phase3InboundReceive(t, delivered); seq != 911 {
						t.Fatal(seq)
					}
					phase3ReadWriteFrame(t, peer)
					return
				}
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
				defer cancel()
				if err := stopOwner(ctx); !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("Stop=%v", err)
				}
				select {
				case seq := <-delivered:
					t.Fatalf("OnRequest %d started before bound return", seq)
				default:
				}
				release()
				ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel2()
				if err := wait(ctx2); err != nil {
					t.Fatal(err)
				}
				if len(delivered) > 1 {
					t.Fatal("duplicate delivery during Stop")
				}
			})
		}
	}
}

// 402: completion FIFO is settlement order, not original request order. Sync
// result delivery must not need a free Completion worker or delivery slot.
func TestPhase4ConcurrencyCompletionOrderingAndSync(t *testing.T) {
	client, conn, peer := phase4ConcurrencyClient(t, ClientConfig{Workers: WorkerConfig{Completion: 3}, Session: SessionConfig{CompletionConcurrency: 1}})
	gate, release := phase4ConcurrencyGate(t)
	entered := make(chan struct{}, 1)
	phase4ConcurrencyAsync(t, conn, context.Background(), func(Response, error) { entered <- struct{}{}; <-gate })
	blocker := phase3ReadWriteFrame(t, peer)
	phase4ConcurrencyResponse(t, peer, blocker.Header.Sequence, "blocker")
	phase3InboundReceive(t, entered)
	order := make(chan string, 3)
	frames := make([]wire.Frame, 3)
	syncResult := make(chan error, 1)
	for i := range frames {
		label := fmt.Sprint(i + 1)
		phase4ConcurrencyAsync(t, conn, context.Background(), func(response Response, err error) {
			if err != nil {
				order <- "error"
				return
			}
			order <- label
			if label == "3" {
				_, err := conn.Request(context.Background(), []byte("nested-sync"), WithMaxResponseBytes(16))
				syncResult <- err
			}
		})
		frames[i] = phase3ReadWriteFrame(t, peer)
	}
	for i := 2; i >= 0; i-- {
		phase4ConcurrencyResponse(t, peer, frames[i].Header.Sequence, fmt.Sprint(i+1))
	}
	phase4ConcurrencyAwaitSlots(t, client, 4, 0)
	select {
	case got := <-order:
		t.Fatalf("callback bypassed blocked lane: %s", got)
	default:
	}
	release()
	if got := phase3InboundReceive(t, order); got != "3" {
		t.Fatalf("first result=%s", got)
	}
	nested := phase3ReadWriteFrame(t, peer)
	if string(nested.Body) != "nested-sync" {
		t.Fatalf("nested frame=%q", nested.Body)
	}
	phase4ConcurrencyResponse(t, peer, nested.Header.Sequence, "sync-ok")
	if err := phase3InboundReceive(t, syncResult); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2", "1"} {
		if got := phase3InboundReceive(t, order); got != want {
			t.Fatalf("got %s want %s", got, want)
		}
	}
	phase4ConcurrencyAwaitSlots(t, client, 0, 0)
}

func TestPhase4ConcurrencyCompletionOverlap(t *testing.T) {
	client, conn, peer := phase4ConcurrencyClient(t, ClientConfig{Workers: WorkerConfig{Completion: 2}, Session: SessionConfig{CompletionConcurrency: 2}})
	gate, release := phase4ConcurrencyGate(t)
	entered := make(chan uint32, 2)
	for i := 0; i < 2; i++ {
		phase4ConcurrencyAsync(t, conn, context.Background(), func(r Response, _ error) { entered <- r.Sequence; <-gate })
		frame := phase3ReadWriteFrame(t, peer)
		phase4ConcurrencyResponse(t, peer, frame.Header.Sequence, "ok")
	}
	first, second := phase3InboundReceive(t, entered), phase3InboundReceive(t, entered)
	if first == second {
		t.Fatal("same callback twice")
	}
	phase4ConcurrencyAwaitSlots(t, client, 2, 0)
	release()
	phase4ConcurrencyAwaitSlots(t, client, 0, 0)
}

// 406: independently hit Session and Owner limits. A settled request frees
// Pending immediately, but its delivery slot survives queued/running callbacks.
func TestPhase4ConcurrencyAsyncSlots(t *testing.T) {
	for _, level := range []string{"session", "owner"} {
		t.Run(level, func(t *testing.T) {
			cfg := ClientConfig{Session: SessionConfig{AsyncSlots: 2, CompletionConcurrency: 1}, OwnerLimits: OwnerLimits{AsyncSlots: 8}, Workers: WorkerConfig{Completion: 2}}
			if level == "owner" {
				cfg.Session.AsyncSlots, cfg.OwnerLimits.AsyncSlots = 8, 2
			}
			client, conn, peer := phase4ConcurrencyClient(t, cfg)
			gate, release := phase4ConcurrencyGate(t)
			entered := make(chan struct{}, 1)
			nested := make(chan error, 1)
			phase4ConcurrencyAsync(t, conn, context.Background(), func(Response, error) {
				entered <- struct{}{}
				_, err := conn.Request(context.Background(), []byte("sync"), WithMaxResponseBytes(16))
				nested <- err
				<-gate
			})
			first := phase3ReadWriteFrame(t, peer)
			phase4ConcurrencyResponse(t, peer, first.Header.Sequence, "one")
			phase3InboundReceive(t, entered)
			syncFrame := phase3ReadWriteFrame(t, peer)
			secondDone := make(chan struct{}, 1)
			secondGate, secondRelease := phase4ConcurrencyGate(t)
			phase4ConcurrencyAsync(t, conn, context.Background(), func(Response, error) { secondDone <- struct{}{}; <-secondGate })
			second := phase3ReadWriteFrame(t, peer)
			phase4ConcurrencyResponse(t, peer, second.Header.Sequence, "two")
			phase4ConcurrencyResponse(t, peer, syncFrame.Header.Sequence, "nested")
			if err := phase3InboundReceive(t, nested); err != nil {
				t.Fatal(err)
			}
			phase4ConcurrencyAwaitSlots(t, client, 2, 0)
			phase3InboundAwait(t, client.owner.connector.owner, client.Stats, func(s Stats) bool { return s.ApplicationBytes == 0 })
			beforeOwner, beforeSession := client.Stats(), conn.Stats()
			var rejectedCalls atomic.Int32
			err := conn.RequestAsync(context.Background(), nil, func(Response, error) { rejectedCalls.Add(1) }, WithMaxResponseBytes(16))
			if !errors.Is(err, ErrCapacity) {
				t.Fatalf("third admission=%v", err)
			}
			afterOwner, afterSession := client.Stats(), conn.Stats()
			for i, pair := range [][2]Stats{{beforeOwner, afterOwner}, {beforeSession, afterSession}} {
				a, b := pair[0], pair[1]
				if a.Pending != b.Pending || a.AsyncSlots != b.AsyncSlots || a.ResponseBytes != b.ResponseBytes || a.ApplicationBytes != b.ApplicationBytes || a.OutboundQueueFrames != b.OutboundQueueFrames || a.OutboundQueueBytes != b.OutboundQueueBytes {
					t.Fatalf("partial reservation level %d: before=%+v after=%+v", i, a, b)
				}
			}
			release()
			phase3InboundReceive(t, secondDone)
			phase4ConcurrencyAwaitSlots(t, client, 1, 0)
			if s := conn.Stats(); s.AsyncSlots != 1 || s.Pending != 0 {
				t.Fatalf("one callback returned but session credit=%+v", s)
			}
			secondRelease()
			phase4ConcurrencyAwaitSlots(t, client, 0, 0)
			phase3AssertNoCredits(t, client.Stats())
			phase3AssertNoCredits(t, conn.Stats())
			if rejectedCalls.Load() != 0 {
				t.Fatal("rejected request ran callback")
			}
		})
	}
}

func TestPhase4ConcurrencySequenceWrapAndReuse(t *testing.T) {
	client, conn, peer := phase4ConcurrencyClient(t, ClientConfig{})
	responses := make(chan Response, 64)
	var calls atomic.Int32
	done := func(r Response, err error) {
		if err == nil {
			responses <- r
		}
		calls.Add(1)
	}
	phase4ConcurrencyAsync(t, conn, context.Background(), done)
	first := phase3ReadWriteFrame(t, peer)
	if first.Header.Sequence != 1 {
		t.Fatalf("initial sequence=%d", first.Header.Sequence)
	}
	entry := phase4ConcurrencyEntry(conn)
	r := client.owner.connector.owner
	entry.mu.Lock()
	r.mu.Lock()
	entry.messages.next = math.MaxUint32 - 1
	r.mu.Unlock()
	entry.mu.Unlock()
	phase4ConcurrencyAsync(t, conn, context.Background(), done)
	last := phase3ReadWriteFrame(t, peer)
	phase4ConcurrencyAsync(t, conn, context.Background(), done)
	wrapped := phase3ReadWriteFrame(t, peer)
	if last.Header.Sequence != math.MaxUint32 || wrapped.Header.Sequence != 2 {
		t.Fatalf("wrap=%d,%d", last.Header.Sequence, wrapped.Header.Sequence)
	}
	const count = 16
	admitted := make(chan error, count)
	for i := 0; i < count; i++ {
		go func() { admitted <- conn.RequestAsync(context.Background(), nil, done, WithMaxResponseBytes(16)) }()
	}
	for i := 0; i < count; i++ {
		if err := phase3InboundReceive(t, admitted); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[uint32]bool{1: true, math.MaxUint32: true, 2: true}
	frames := []wire.Frame{last, wrapped}
	for i := 0; i < count; i++ {
		f := phase3ReadWriteFrame(t, peer)
		if f.Header.Sequence == 0 || seen[f.Header.Sequence] {
			t.Fatalf("duplicate/zero sequence=%d", f.Header.Sequence)
		}
		seen[f.Header.Sequence] = true
		frames = append(frames, f)
	}
	if got := conn.Stats().Pending; got != count+3 {
		t.Fatalf("Pending overwritten: %d", got)
	}
	phase4ConcurrencyResponse(t, peer, 1, "original")
	if got := phase3InboundReceive(t, responses); string(got.Payload) != "original" {
		t.Fatal(got)
	}
	phase4ConcurrencyResponse(t, peer, 1, "late-before")
	phase3InboundAwait(t, r, client.Stats, func(s Stats) bool { return s.LateResponses == 1 })
	entry.mu.Lock()
	r.mu.Lock()
	entry.messages.next = 0
	r.mu.Unlock()
	entry.mu.Unlock()
	phase4ConcurrencyAsync(t, conn, context.Background(), done)
	reused := phase3ReadWriteFrame(t, peer)
	if reused.Header.Sequence != 1 {
		t.Fatalf("reuse=%d", reused.Header.Sequence)
	}
	// An old response on a reused number is indistinguishable on this wire.
	phase4ConcurrencyResponse(t, peer, 1, "old-after-reuse")
	if got := phase3InboundReceive(t, responses); string(got.Payload) != "old-after-reuse" {
		t.Fatal(got)
	}
	phase4ConcurrencyResponse(t, peer, 1, "new-now-late")
	phase3InboundAwait(t, r, client.Stats, func(s Stats) bool { return s.LateResponses == 2 })
	for _, f := range frames {
		phase4ConcurrencyResponse(t, peer, f.Header.Sequence, "ok")
	}
	for range frames {
		phase3InboundReceive(t, responses)
	}
	phase4ConcurrencyAwaitSlots(t, client, 0, 0)
	if calls.Load() != count+4 {
		t.Fatalf("calls=%d", calls.Load())
	}
	if current, ok := client.Connection(); !ok || current.Info().ID != conn.Info().ID {
		t.Fatal("sequence wrap rebound or closed session")
	}
	if conn.Stats().LateResponses != 2 {
		t.Fatal("session late count")
	}
}

// 423: context cancellation and deadline, each in all three transport stages.
// A blocked pipe Write is a deterministic writer-ownership barrier.
func TestPhase4ConcurrencyAcceptedContextStages(t *testing.T) {
	for _, stage := range []string{"queued", "writing", "awaiting"} {
		for _, ending := range []string{"cancel", "deadline"} {
			t.Run(stage+"/"+ending, func(t *testing.T) {
				h := phase3NewWriteHarness(t, SessionConfig{})
				writeEntered := make(chan struct{}, 1)
				gate, release := phase4ConcurrencyGate(t)
				conn, _, peer := h.connect(t, func(c net.Conn, p []byte) (int, error) { writeEntered <- struct{}{}; <-gate; return c.Write(p) })
				if stage == "queued" {
					if err := conn.SendOneWay([]byte("blocker")); err != nil {
						t.Fatal(err)
					}
					phase3InboundReceive(t, writeEntered)
				}
				ctx, cancel := context.WithCancel(context.Background())
				cause := error(context.Canceled)
				if ending == "deadline" {
					cancel()
					ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
					cause = context.DeadlineExceeded
				}
				defer cancel()
				result := phase3StartWriteRequest(t, h.client, true, ctx, []byte("request"))
				var seq uint32
				if stage != "queued" {
					phase3InboundReceive(t, writeEntered)
				}
				if stage == "awaiting" {
					release()
					seq = phase3ReadWriteFrame(t, peer).Header.Sequence
				}
				if ending == "cancel" {
					cancel()
				}
				err := phase3InboundReceive(t, result.result)
				state := Unknown
				if stage == "queued" {
					state = NotSent
				}
				phase3AssertRequestError(t, err, cause, state)
				if _, ok := h.client.Connection(); !ok {
					t.Fatal("context ended the connection/current write")
				}
				if stage != "awaiting" {
					release()
					f := phase3ReadWriteFrame(t, peer)
					if stage == "writing" {
						seq = f.Header.Sequence
					} else if string(f.Body) != "blocker" {
						t.Fatal("queued cancellation wrote request")
					}
				}
				if seq != 0 {
					phase4ConcurrencyResponse(t, peer, seq, "late")
					phase3InboundAwait(t, h.client.owner.connector.owner, h.client.Stats, func(s Stats) bool { return s.LateResponses == 1 })
				}
				phase3WaitWriteConsumers(t, h)
				phase3InboundAwait(t, h.client.owner.connector.owner, h.client.Stats, func(s Stats) bool { return s.ApplicationBytes == 0 })
				phase3AssertSingleWriteResult(t, result)
				phase3AssertNoCredits(t, h.client.Stats())
			})
		}
	}
}

func TestPhase4ConcurrencyQueuedCompletionImmutable(t *testing.T) {
	client, conn, peer := phase4ConcurrencyClient(t, ClientConfig{Session: SessionConfig{CompletionConcurrency: 1}})
	gate, release := phase4ConcurrencyGate(t)
	entered := make(chan struct{}, 1)
	phase4ConcurrencyAsync(t, conn, context.Background(), func(Response, error) { entered <- struct{}{}; <-gate })
	first := phase3ReadWriteFrame(t, peer)
	phase4ConcurrencyResponse(t, peer, first.Header.Sequence, "first")
	phase3InboundReceive(t, entered)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan requestResult, 2)
	phase4ConcurrencyAsync(t, conn, ctx, func(r Response, e error) { got <- requestResult{r, e} })
	second := phase3ReadWriteFrame(t, peer)
	phase4ConcurrencyResponse(t, peer, second.Header.Sequence, "settled")
	phase4ConcurrencyAwaitSlots(t, client, 2, 0)
	cancel()
	phase4ConcurrencyAwaitSlots(t, client, 2, 0)
	release()
	result := phase3InboundReceive(t, got)
	if result.err != nil || string(result.response.Payload) != "settled" {
		t.Fatalf("settled result changed: %+v", result)
	}
	phase4ConcurrencyAwaitSlots(t, client, 0, 0)
	select {
	case duplicate := <-got:
		t.Fatalf("duplicate result: %+v", duplicate)
	default:
	}
}

// Exercise response-vs-cancel and response-vs-request-timeout in each transport
// stage. Pending observation identifies the frame; no result path is mocked.
func TestPhase4ConcurrencyTransportWinnerRaces(t *testing.T) {
	for _, stage := range []string{"queued", "writing", "awaiting"} {
		for _, ending := range []string{"cancel", "timeout"} {
			t.Run(stage+"/"+ending, func(t *testing.T) {
				for iteration := 0; iteration < 4; iteration++ {
					timeout := 30 * time.Millisecond
					session := SessionConfig{}
					if ending == "timeout" {
						session.RequestTimeout = &timeout
					}
					h := phase3NewWriteHarness(t, session)
					entered := make(chan struct{}, 1)
					gate, release := phase4ConcurrencyGate(t)
					conn, _, peer := h.connect(t, func(c net.Conn, p []byte) (int, error) { entered <- struct{}{}; <-gate; return c.Write(p) })
					if stage == "queued" {
						if err := conn.SendOneWay([]byte("blocker")); err != nil {
							t.Fatal(err)
						}
						phase3InboundReceive(t, entered)
					}
					ctx, cancel := context.WithCancel(context.Background())
					result := make(chan requestResult, 2)
					var calls atomic.Int32
					phase4ConcurrencyAsync(t, conn, ctx, func(r Response, e error) { calls.Add(1); result <- requestResult{r, e} })
					if stage != "queued" {
						phase3InboundReceive(t, entered)
					}
					entry := phase4ConcurrencyEntry(conn)
					r := h.client.owner.connector.owner
					entry.mu.Lock()
					r.mu.Lock()
					var seq uint32
					for sequence := range entry.messages.pending {
						seq = sequence
					}
					r.mu.Unlock()
					entry.mu.Unlock()
					if seq == 0 {
						t.Fatal("request settled before stage barrier")
					}
					if stage == "awaiting" {
						release()
						frame := phase3ReadWriteFrame(t, peer)
						if frame.Header.Sequence != seq {
							t.Fatal(frame.Header)
						}
					}
					start := make(chan struct{})
					finished := make(chan struct{}, 2)
					go func() {
						<-start
						if ending == "timeout" {
							timer := time.NewTimer(timeout)
							defer timer.Stop()
							<-timer.C
						}
						frame, _ := wire.EncodeStreamResponse(seq, wire.StatusOK, []byte("response"))
						_, _ = peer.Write(frame)
						finished <- struct{}{}
					}()
					go func() {
						<-start
						if ending == "cancel" {
							cancel()
						}
						finished <- struct{}{}
					}()
					close(start)
					got := phase3InboundReceive(t, result)
					if got.err == nil {
						if string(got.response.Payload) != "response" {
							t.Fatal(got)
						}
					} else {
						cause := error(context.Canceled)
						if ending == "timeout" {
							cause = ErrRequestTimeout
						}
						state := Unknown
						if stage == "queued" {
							state = NotSent
						}
						phase3AssertRequestError(t, got.err, cause, state)
					}
					phase3InboundReceive(t, finished)
					phase3InboundReceive(t, finished)
					cancel()
					conn.Close()
					release()
					_ = peer.Close()
					phase3WaitWriteConsumers(t, h)
					if calls.Load() != 1 {
						t.Fatalf("callbacks=%d", calls.Load())
					}
					select {
					case duplicate := <-result:
						t.Fatalf("duplicate=%+v", duplicate)
					default:
					}
				}
			})
		}
	}
}

// 401/423: independently released contenders exercise real reader, context
// AfterFunc, deadline and close paths; only one result may reach the consumer.
func TestPhase4ConcurrencyResultWinnerRaces(t *testing.T) {
	for _, other := range []string{"cancel", "deadline", "close"} {
		t.Run(other, func(t *testing.T) {
			for iteration := 0; iteration < 12; iteration++ {
				client, conn, peer := phase4ConcurrencyClient(t, ClientConfig{})
				ctx, cancel := context.WithCancel(context.Background())
				if other == "deadline" {
					cancel()
					ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(20*time.Millisecond))
				}
				result := make(chan requestResult, 4)
				var calls atomic.Int32
				phase4ConcurrencyAsync(t, conn, ctx, func(r Response, e error) { calls.Add(1); result <- requestResult{r, e} })
				frame := phase3ReadWriteFrame(t, peer)
				gate := make(chan struct{})
				finished := make(chan struct{}, 2)
				go func() {
					<-gate
					p, _ := wire.EncodeStreamResponse(frame.Header.Sequence, wire.StatusOK, []byte("winner"))
					_, _ = peer.Write(p)
					finished <- struct{}{}
				}()
				go func() {
					<-gate
					switch other {
					case "cancel":
						cancel()
					case "deadline":
						<-ctx.Done()
					case "close":
						conn.Close()
					}
					finished <- struct{}{}
				}()
				close(gate)
				got := phase3InboundReceive(t, result)
				if got.err == nil && string(got.response.Payload) != "winner" {
					t.Fatalf("bad response %+v", got)
				}
				if got.err != nil {
					var request *RequestError
					if !errors.As(got.err, &request) || request.SendState != Unknown {
						t.Fatalf("bad loser error %v", got.err)
					}
				}
				phase3InboundReceive(t, finished)
				phase3InboundReceive(t, finished)
				cancel()
				phase4ConcurrencyAwaitSlots(t, client, 0, 0)
				if calls.Load() != 1 {
					t.Fatalf("callbacks=%d", calls.Load())
				}
				client.owner.shutdown()
			}
		})
	}
}
