package core

import (
	"bufio"
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func TestClientRefusesOnlyOverflow(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	handled := make(chan string, 4)
	server, client, sender, receiver := startInboundTestPair(t, nil, []ClientOption{
		WithClientSessionOptions(WithProtocolVersion(ProtocolVersionV2), WithMaxIncomingApplicationFrames(1), WithRejectOverloadedRequests()),
		WithClientOnRequestHandler(func(s *Session, req Request) {
			if string(req.Payload) == "first" {
				close(started)
				<-release
			}
			handled <- string(req.Payload)
			if err := s.SendResponse(req.Sequence, nil, StatusBusy); !errors.Is(err, ErrProtocol) {
				t.Errorf("manual Busy accepted: %v", err)
			}
			if err := s.SendResponse(req.Sequence, req.Payload, StatusOK); err != nil {
				t.Error(err)
			}
		}),
	})
	defer unblock()
	send := func(msg string) <-chan inboundResult {
		t.Helper()
		ch := make(chan inboundResult, 1)
		if _, err := sender.SendRequest([]byte(msg), func(r Response, err error) { ch <- inboundResult{r, err} }); err != nil {
			t.Fatal(err)
		}
		return ch
	}
	first := send("first")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first handler did not start")
	}
	second := send("queued")
	busy := inboundCompletion(t, send("refused"))
	if busy.err != nil || busy.response.Status != StatusBusy || len(busy.response.Payload) != 0 || receiver.State() != SessionStateBound {
		t.Fatalf("expected bodyless Busy on a live session: %+v", busy)
	}
	unblock()
	check := func(ch <-chan inboundResult, want string) {
		t.Helper()
		got := inboundCompletion(t, ch)
		if got.err != nil || got.response.Status != StatusOK || string(got.response.Payload) != want || <-handled != want {
			t.Fatalf("expected %q, got %+v", want, got)
		}
	}
	check(first, "first")
	check(second, "queued")
	check(send("later"), "later")
	if len(handled) != 0 {
		t.Fatal("refused request reached the handler")
	}
	want := OverloadStats{InboundFrameLimitRefusals: 1, BusyResponsesSent: 1}
	if got := receiver.Stats().OverloadStats; got != want || client.Stats().OverloadStats != want {
		t.Fatalf("client overload session=%+v owner=%+v", got, client.Stats().OverloadStats)
	}
	if sender.Stats().BusyResponsesReceived != 1 || server.Stats().BusyResponsesReceived != 1 {
		t.Fatal("missing matched Busy completion")
	}
	receiver.Close()
	waitDone(t, receiver)
	if client.Stats().OverloadStats != want {
		t.Fatal("closed session lost client lifetime counters")
	}
}

func TestBusyIsReservedForEmptyStreamResponses(t *testing.T) {
	for _, tc := range []struct {
		command wire.CommandID
		body    []byte
	}{
		{wire.CommandStreamRequest, nil},
		{wire.CommandEnquireLinkResponse, nil},
		{wire.CommandStreamResponse, []byte("not empty")},
	} {
		data, err := wire.EncodeFrame(tc.command, wire.CommandStatus(StatusBusy), 1, tc.body)
		if err != nil {
			t.Fatal(err)
		}
		s := &Session{reader: bufio.NewReader(bytes.NewReader(data))}
		if _, err := s.readFrame(); !errors.Is(err, ErrProtocol) {
			t.Fatalf("command %d: %v", tc.command, err)
		}
	}
}

func TestBusyDiscardOnClose(t *testing.T) {
	s := newSession(nil, sessionConfig{}, sessionIdentity{}, nil, sessionHandlers{})
	s.setStateLocked(SessionStateBound)
	if err := s.enqueueBusyResponse(1); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.releaseFrameChargeLocked(s.appQueue[0])
	s.appQueue = nil
	s.mu.Unlock()
	if s.Stats().BusyResponsesDropped != 1 || s.resources.busyResponsesDropped.Load() != 1 || s.pendingBusyResponses != 0 {
		t.Fatal("discard did not return the slot and count one dropped reply")
	}
}
