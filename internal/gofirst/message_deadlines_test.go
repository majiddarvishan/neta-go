package gofirst

import (
	"errors"
	"math/rand"
	"testing"
	"time"
)

func TestPendingDeadlinesIndexedRemoval(t *testing.T) {
	rng := rand.New(rand.NewSource(20261228))
	var heap pendingDeadlines
	var requests []*pendingRequest
	base := time.Unix(1, 0)
	check := func() {
		t.Helper()
		for i, p := range heap {
			if p.deadlineIndex != i || i > 0 && p.deadline.Before(heap[(i-1)/2].deadline) {
				t.Fatalf("invalid heap at %d: index=%d", i, p.deadlineIndex)
			}
		}
		for _, p := range heap[len(heap):cap(heap)] {
			if p != nil {
				t.Fatal("heap retained a removed request in its backing array")
			}
		}
	}
	for _, value := range rng.Perm(257) {
		p := &pendingRequest{deadline: base.Add(time.Duration(value % 23)), deadlineIndex: -1}
		requests = append(requests, p)
		heap.add(p)
		check()
	}
	for _, i := range rng.Perm(len(requests)) {
		p := requests[i]
		heap.remove(p)
		if p.deadlineIndex != -1 {
			t.Fatal("removed request still has a heap index")
		}
		heap.remove(p)
		check()
	}
	for cycle := 0; cycle < 1000; cycle++ {
		for _, p := range requests[:8] {
			heap.add(p)
		}
		previous := base
		for len(heap) != 0 {
			p := heap[0]
			if p.deadline.Before(previous) {
				t.Fatal("root expiry order moved backwards")
			}
			previous = p.deadline
			heap.remove(p)
		}
		check()
	}
}

func wakeTestEntry(r *bindRegistry) *bindEntry {
	return &bindEntry{owner: r, done: make(chan struct{}), messages: &messageSession{
		pending: make(map[uint32]*pendingRequest), writeWake: make(chan struct{}, 1),
		timerWake: make(chan struct{}, 1), lastActivity: time.Now(),
	}}
}

func wakeTestRegistry(t *testing.T) *bindRegistry {
	t.Helper()
	zero := time.Duration(0)
	settings, err := normalizeSettings(SessionConfig{EnquireIdle: &zero}, OwnerLimits{}, WorkerConfig{Application: 3, Completion: 3, Lifecycle: 3, IdleTimeout: phase2Duration(time.Hour)}, ReconnectConfig{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := newConfiguredBindRegistry(bindLimits{}, settings, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.messages = newMessageOwner(settings, Handlers{}, false)
	t.Cleanup(r.cancel)
	return r
}

func TestMessageWakeIsolationAndCoalescing(t *testing.T) {
	r := wakeTestRegistry(t)
	e, other := wakeTestEntry(r), wakeTestEntry(r)
	m := e.messages
	p := &pendingRequest{deadline: time.Now().Add(time.Hour), deadlineIndex: -1}
	m.deadlines.add(p)
	m.out = []*outgoingFrame{{}}
	allocs := testing.AllocsPerRun(1000, func() {
		e.mu.Lock()
		r.mu.Lock()
		e.signalMessagesLocked()
		r.mu.Unlock()
		e.mu.Unlock()
	})
	if allocs != 0 || r.changed != nil || len(m.writeWake) != 1 || len(m.timerWake) != 1 {
		t.Fatalf("unsubscribed notification: allocs=%g writer=%d timer=%d", allocs, len(m.writeWake), len(m.timerWake))
	}
	if len(other.messages.writeWake) != 0 || len(other.messages.timerWake) != 0 || len(r.applicationWake) != 0 || len(r.completionWake) != 0 || len(r.lifecycleWake) != 0 {
		t.Fatal("one session woke unrelated producers or workers")
	}
	<-m.writeWake
	<-m.timerWake
	m.out = nil
	m.timerDeadline = p.deadline
	r.mu.Lock()
	e.signalMessagesLocked()
	r.mu.Unlock()
	if len(m.writeWake) != 0 || len(m.timerWake) != 0 {
		t.Fatal("no work or earlier deadline still woke a producer")
	}
	m.probeDeadline = p.deadline.Add(-time.Minute)
	r.mu.Lock()
	e.signalMessagesLocked()
	r.mu.Unlock()
	if len(m.timerWake) != 1 || len(m.writeWake) != 0 {
		t.Fatal("earlier probe failed to wake only its timer")
	}
	<-m.timerWake
	e.closed = true
	r.mu.Lock()
	e.signalMessagesLocked()
	r.mu.Unlock()
	if len(m.writeWake) != 1 || len(m.timerWake) != 1 {
		t.Fatal("closure did not wake both producers before transport Close returns")
	}
}

func TestRegistryLazyChangeGenerations(t *testing.T) {
	r := wakeTestRegistry(t)
	r.mu.Lock()
	defer r.mu.Unlock()
	first := r.changeLocked()
	if first != r.changeLocked() {
		t.Fatal("observers did not share the current generation")
	}
	r.signalLocked()
	select {
	case <-first:
	default:
		t.Fatal("subscribed observer was not notified")
	}
	if r.changed != nil {
		t.Fatal("signal eagerly allocated another generation")
	}
	r.signalLocked()
	second := r.changeLocked()
	if first == second {
		t.Fatal("new observer received an already closed generation")
	}
	select {
	case <-second:
		t.Fatal("old notification leaked into the next generation")
	default:
	}
	r.signalLocked()
	select {
	case <-second:
	default:
		t.Fatal("new observer lost its notification")
	}
}

func TestMessageTimerEarlierDeadlineAndIdleStart(t *testing.T) {
	r := wakeTestRegistry(t)
	e := wakeTestEntry(r)
	r.timers = 1
	finished := make(chan struct{})
	go func() { e.runMessageTimers(); close(finished) }()
	t.Cleanup(func() {
		e.mu.Lock()
		r.mu.Lock()
		e.closed = true
		e.signalMessagesLocked()
		r.mu.Unlock()
		e.mu.Unlock()
		phase2Receive(t, finished)
	})
	add := func(sequence uint32, deadline time.Time) *pendingRequest {
		t.Helper()
		p := &pendingRequest{sequence: sequence, deadline: deadline, deadlineIndex: -1, frame: &outgoingFrame{}, result: make(chan requestResult, 1)}
		e.mu.Lock()
		r.mu.Lock()
		e.messages.pending[sequence] = p
		e.messages.deadlines.add(p)
		e.messages.used.Pending++
		r.messages.used.Pending++
		e.signalMessagesLocked()
		r.mu.Unlock()
		e.mu.Unlock()
		return p
	}
	first := add(1, time.Now().Add(time.Hour))
	await := time.NewTicker(time.Millisecond)
	defer await.Stop()
	limit := time.NewTimer(5 * time.Second)
	defer limit.Stop()
	for {
		e.mu.Lock()
		armed := e.messages.timerDeadline.Equal(first.deadline)
		e.mu.Unlock()
		if armed {
			break
		}
		select {
		case <-await.C:
		case <-limit.C:
			t.Fatal("timer failed to arm the first request after idle start")
		}
	}
	second := add(2, time.Now().Add(-time.Second))
	if result := phase2Receive(t, second.result); !errors.Is(result.err, ErrRequestTimeout) {
		t.Fatalf("earlier deadline result: %v", result.err)
	}
	e.cancelRequest(first, errors.New("test cancellation"))
	phase2Receive(t, first.result)
	third := add(3, time.Now().Add(-time.Second))
	if result := phase2Receive(t, third.result); !errors.Is(result.err, ErrRequestTimeout) {
		t.Fatalf("deadline after earliest cancellation: %v", result.err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.messages.deadlines) != 0 || len(e.messages.pending) != 0 || e.messages.used.Pending != 0 || e.messages.used.RequestTimeouts != 2 || first.deadlineIndex != -1 || second.deadlineIndex != -1 || third.deadlineIndex != -1 {
		t.Fatalf("timer settlement left pending state: %+v", e.messages.used)
	}
}
