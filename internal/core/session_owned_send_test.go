package core

import (
	"bytes"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/v2/internal/wire"
)

func TestOwnedSendsTransmitPayloadWithoutSnapshot(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	config := defaultSessionConfig()
	config.enquireLinkIdleInterval = 0
	dispatcher := &testSessionDispatcher{}
	session := newTestBoundSession(local, config, dispatcher, sessionHandlers{})
	defer func() { session.Close(); waitDone(t, session) }()

	large := bytes.Repeat([]byte("x"), 200<<10) // larger than one write batch
	requestSeq, err := session.SendRequestOwned(large, func(Response, error) {})
	if err != nil {
		t.Fatalf("SendRequestOwned: %v", err)
	}
	oneWaySeq, err := session.SendNoWaitOwned([]byte("event"))
	if err != nil {
		t.Fatalf("SendNoWaitOwned: %v", err)
	}
	empty, err := session.SendNoWaitOwned(nil)
	if err != nil {
		t.Fatalf("SendNoWaitOwned(nil): %v", err)
	}

	first := readWireFrame(t, peer)
	if first.Header.Command != wire.CommandStreamRequest || first.Header.Sequence != requestSeq ||
		int(first.Header.Length) != wire.HeaderSize+len(large) || !bytes.Equal(first.Body, large) {
		t.Fatalf("owned Request frame mismatch: %+v len(body)=%d", first.Header, len(first.Body))
	}
	second := readWireFrame(t, peer)
	if second.Header.Sequence != oneWaySeq || string(second.Body) != "event" {
		t.Fatalf("owned one-way frame mismatch: %+v %q", second.Header, second.Body)
	}
	third := readWireFrame(t, peer)
	if third.Header.Sequence != empty || len(third.Body) != 0 || third.Header.Length != wire.HeaderSize {
		t.Fatalf("owned empty frame mismatch: %+v", third.Header)
	}

	// The Writer releases charges after its vectored write returns, which can
	// trail the peer's read; poll briefly.
	deadline := time.Now().Add(2 * time.Second)
	for {
		session.mu.Lock()
		queued := session.queuedAppBytes
		session.mu.Unlock()
		if queued == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued Application bytes after write = %d", queued)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestOwnedSendErrorsLeaveOwnershipWithCaller(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	config := defaultSessionConfig()
	config.enquireLinkIdleInterval = 0
	session := newTestBoundSession(local, config, &testSessionDispatcher{}, sessionHandlers{})
	defer func() { session.Close(); waitDone(t, session) }()

	tooLarge := make([]byte, wire.MaxBodySize+1)
	if _, err := session.SendNoWaitOwned(tooLarge); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized owned send = %v; want ErrFrameTooLarge", err)
	}
	if _, err := session.SendRequestOwned([]byte("x"), nil); !errors.Is(err, ErrNilHandler) {
		t.Fatalf("nil handler = %v; want ErrNilHandler", err)
	}
}
