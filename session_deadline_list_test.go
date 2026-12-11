package neta

import (
	"testing"
	"time"
)

func deadlineOrder(s *Session) []uint32 {
	var out []uint32
	var prev *pendingRequest
	for p := s.deadlineHead; p != nil; p = p.deadlineNext {
		if p.deadlinePrev != prev {
			panic("broken back link")
		}
		out = append(out, p.sequence)
		prev = p
	}
	if s.deadlineTail != prev {
		panic("tail does not match last node")
	}
	return out
}

func equalSequences(a, b []uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestDeadlineListKeepsDeadlineOrder(t *testing.T) {
	s := &Session{pending: make(map[uint32]*pendingRequest)}
	base := time.Now()
	add := func(seq uint32, offset time.Duration) (*pendingRequest, bool) {
		p := &pendingRequest{deadline: base.Add(offset)}
		return p, s.addPendingLocked(seq, p)
	}
	if _, earliest := add(1, 10*time.Millisecond); !earliest {
		t.Fatal("first Request must become earliest")
	}
	if _, earliest := add(2, 20*time.Millisecond); earliest {
		t.Fatal("later Request must not become earliest")
	}
	mid, _ := add(3, 15*time.Millisecond)
	if _, earliest := add(4, 5*time.Millisecond); !earliest {
		t.Fatal("earlier Request must become earliest")
	}
	if got, want := deadlineOrder(s), []uint32{4, 1, 3, 2}; !equalSequences(got, want) {
		t.Fatalf("order = %v; want %v", got, want)
	}

	s.settlePendingLocked(mid)
	if got, want := deadlineOrder(s), []uint32{4, 1, 2}; !equalSequences(got, want) {
		t.Fatalf("after settle order = %v; want %v", got, want)
	}
	if _, ok := s.pending[3]; !ok {
		t.Fatal("settle must keep the map entry until Completion release")
	}
	s.settlePendingLocked(mid) // idempotent
	s.resetPendingLocked()
	if s.deadlineHead != nil || s.deadlineTail != nil || len(s.pending) != 0 {
		t.Fatal("reset must clear list and map")
	}
}

func TestNextDeadlineUsesListHead(t *testing.T) {
	config := defaultSessionConfig()
	config.enquireLinkIdleInterval = 0
	s := &Session{config: config, state: SessionStateBound, pending: make(map[uint32]*pendingRequest)}
	base := time.Now().Add(time.Minute)
	for i := uint32(1); i <= 1000; i++ {
		s.addPendingLocked(i, &pendingRequest{deadline: base.Add(time.Duration(i) * time.Millisecond)})
	}
	if got := s.nextDeadlineLocked(); !got.Equal(base.Add(time.Millisecond)) {
		t.Fatalf("next deadline = %v; want first admitted deadline", got)
	}
}
