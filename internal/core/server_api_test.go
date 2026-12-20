package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

func waitConnections(t *testing.T, server *Server, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(server.Connections()) != want && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(server.Connections()); got != want {
		t.Fatalf("Connections() = %d; want %d", got, want)
	}
}

// Server-originated traffic is addressed by system ID only.
func TestServerSendsBySystemID(t *testing.T) {
	server := startEchoServer(t)
	received := make(chan string, 8)
	handlerFor := func(name string) ClientOption {
		return WithClientOnRequestHandler(func(session *Session, request Request) {
			received <- name + ":" + string(request.Payload)
			_ = session.SendResponse(request.Sequence, append([]byte(name+">"), request.Payload...), StatusOK)
		})
	}
	connectTestClient(t, server, "east", handlerFor("east"))
	connectTestClient(t, server, "west", handlerFor("west"))
	waitConnections(t, server, 2)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	response, err := server.Request(ctx, "west", []byte("ping"))
	if err != nil {
		t.Fatalf("Request(west): %v", err)
	}
	if string(response.Payload) != "west>ping" || <-received != "west:ping" {
		t.Fatalf("Request(west) routed wrongly: %q", response.Payload)
	}

	done := make(chan Response, 1)
	if _, err := server.SendRequest("east", []byte("async"), func(r Response, err error) {
		if err != nil {
			t.Errorf("SendRequest completion: %v", err)
		}
		done <- r
	}); err != nil {
		t.Fatalf("SendRequest(east): %v", err)
	}
	if r := <-done; string(r.Payload) != "east>async" || <-received != "east:async" {
		t.Fatalf("SendRequest(east) routed wrongly: %q", r.Payload)
	}
	if _, err := server.SendRequestOwned("east", []byte("owned"), func(Response, error) {}); err != nil {
		t.Fatalf("SendRequestOwned(east): %v", err)
	}
	if got := <-received; got != "east:owned" {
		t.Fatalf("SendRequestOwned routed to %q", got)
	}

	for name, call := range map[string]func() error{
		"Request":          func() error { _, err := server.Request(ctx, "north", nil); return err },
		"SendRequest":      func() error { _, err := server.SendRequest("north", nil, func(Response, error) {}); return err },
		"SendRequestOwned": func() error { _, err := server.SendRequestOwned("north", nil, func(Response, error) {}); return err },
		"SendNoWait":       func() error { _, err := server.SendNoWait("north", nil); return err },
		"SendNoWaitOwned":  func() error { _, err := server.SendNoWaitOwned("north", nil); return err },
		"CloseConnection":  func() error { return server.CloseConnection("north") },
		"UnbindConnection": func() error { return server.UnbindConnection(ctx, "north") },
	} {
		if err := call(); !errors.Is(err, ErrUnknownConnection) {
			t.Errorf("%s(unknown) = %v; want ErrUnknownConnection", name, err)
		}
	}
}

func TestServerSendNoWaitBySystemID(t *testing.T) {
	server := startEchoServer(t)
	received := make(chan string, 2)
	connectTestClient(t, server, "east", WithClientOnRequestHandler(func(_ *Session, request Request) {
		received <- string(request.Payload)
	}))
	waitConnections(t, server, 1)
	if _, err := server.SendNoWait("east", []byte("one-way")); err != nil {
		t.Fatalf("SendNoWait: %v", err)
	}
	if _, err := server.SendNoWaitOwned("east", []byte("owned")); err != nil {
		t.Fatalf("SendNoWaitOwned: %v", err)
	}
	for _, want := range []string{"one-way", "owned"} {
		select {
		case got := <-received:
			if got != want {
				t.Fatalf("received %q; want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%q not delivered", want)
		}
	}
}

// The public handlers carry the system ID, and SendResponse answers on the
// delivering connection, including asynchronously after the handler returned.
func TestServerSessionFreeHandlers(t *testing.T) {
	bound := make(chan string, 1)
	closed := make(chan string, 1)
	requests := make(chan Request, 1)
	var server *Server
	server = startEchoServer(t,
		WithServerOnBoundHandler(func(systemID string) { bound <- systemID }),
		WithServerOnRequestHandler(func(systemID string, req Request) {
			if systemID != "east" {
				t.Errorf("request systemID = %q", systemID)
			}
			requests <- req
		}),
		WithServerOnCloseHandler(func(systemID string, _ error, _ SessionDiagnostics) { closed <- systemID }),
	)
	client := connectTestClient(t, server, "east")
	if got := <-bound; got != "east" {
		t.Fatalf("bound systemID = %q", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := make(chan Response, 1)
	go func() {
		response, err := client.Request(ctx, []byte("hello"))
		if err != nil {
			t.Errorf("client Request: %v", err)
		}
		result <- response
	}()
	req := <-requests // the handler has already returned
	if err := server.SendResponse(req, []byte("later"), StatusOK); err != nil {
		t.Fatalf("SendResponse: %v", err)
	}
	if r := <-result; string(r.Payload) != "later" {
		t.Fatalf("response payload = %q", r.Payload)
	}
	if err := server.SendResponse(Request{Sequence: req.Sequence}, nil, StatusOK); !errors.Is(err, ErrForeignRequest) {
		t.Fatalf("SendResponse(constructed Request) = %v; want ErrForeignRequest", err)
	}

	info, ok := server.Connection("east")
	if !ok || info.SystemID != "east" || info.State != SessionStateBound || info.RemoteAddr == nil {
		t.Fatalf("Connection(east) = %+v, %v", info, ok)
	}
	if _, ok := server.ConnectionDiagnostics("east"); !ok {
		t.Fatal("ConnectionDiagnostics(east) not found")
	}
	if err := server.CloseConnection("east"); err != nil {
		t.Fatalf("CloseConnection: %v", err)
	}
	select {
	case got := <-closed:
		if got != "east" {
			t.Fatalf("closed systemID = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnClose not delivered")
	}
	if _, ok := server.Connection("east"); ok {
		t.Fatal("closed connection still listed")
	}
}

// A late Response for a closed connection must fail and must never reach a
// reconnected connection that reuses the same system ID and sequence.
func TestServerSendResponseNeverCrossesReconnect(t *testing.T) {
	requests := make(chan Request, 4)
	server := startEchoServer(t, WithServerOnRequestHandler(func(_ string, req Request) {
		requests <- req
	}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	first := connectTestClient(t, server, "east")
	go func() { _, _ = first.Request(ctx, []byte("old")) }()
	old := <-requests
	if err := first.Stop(ctx); err != nil {
		t.Fatalf("Stop first client: %v", err)
	}
	waitConnections(t, server, 0)

	second := connectTestClient(t, server, "east")
	result := make(chan Response, 1)
	go func() {
		response, err := second.Request(ctx, []byte("new"))
		if err != nil {
			t.Errorf("second Request: %v", err)
		}
		result <- response
	}()
	current := <-requests
	if current.Sequence != old.Sequence {
		t.Fatalf("test precondition: sequences differ (%d, %d)", old.Sequence, current.Sequence)
	}
	if old.Connection() == current.Connection() || old.Connection().Bound() || !current.Connection().Bound() {
		t.Fatal("reconnect did not replace the connection reference")
	}
	if _, err := old.Connection().SendRequest([]byte("stale"), func(Response, error) {}); err == nil {
		t.Fatal("stale connection sent to the replacement")
	}
	old.Connection().Close()
	if err := server.SendResponse(current, nil, StatusBusy); !errors.Is(err, ErrProtocol) {
		t.Fatalf("manual Server busy response: %v", err)
	}
	if err := server.SendResponse(old, []byte("stale"), StatusOK); err == nil {
		t.Fatal("SendResponse for a closed connection succeeded")
	}
	if err := server.SendResponse(current, []byte("fresh"), StatusOK); err != nil {
		t.Fatalf("SendResponse(current): %v", err)
	}
	if r := <-result; string(r.Payload) != "fresh" {
		t.Fatalf("reconnected client received %q; want fresh", r.Payload)
	}
}

func TestServerUnbindConnection(t *testing.T) {
	server := startEchoServer(t)
	connectTestClient(t, server, "east")
	waitConnections(t, server, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.UnbindConnection(ctx, "east"); err != nil {
		t.Fatalf("UnbindConnection: %v", err)
	}
	waitConnections(t, server, 0)
}
