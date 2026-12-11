package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

// startEchoServer starts a Server whose OnRequest echoes the payload with
// StatusOK, except payload "fail" which is answered with StatusFailed.
func startEchoServer(t *testing.T, options ...ServerOption) *Server {
	t.Helper()
	var base []ServerOption
	if !hasServerListener(options) {
		base = append(base, WithServerListenAddress("127.0.0.1:0"))
	}
	base = append(base,
		withServerSessionOnRequest(func(session *Session, request Request) {
			status := StatusOK
			if string(request.Payload) == "fail" {
				status = StatusFailed
			}
			_ = session.SendResponse(request.Sequence, request.Payload, status)
		}),
	)
	server, err := NewServer(append(base, options...)...)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := server.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Stop(ctx)
	})
	return server
}

func connectTestClient(t *testing.T, server *Server, systemID string, options ...ClientOption) *Client {
	t.Helper()
	base := []ClientOption{
		WithClientAddress(server.Addr().String()),
		WithClientSystemID(systemID),
	}
	client, err := NewClient(append(base, options...)...)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Stop(ctx)
	})
	return client
}

func TestSessionAndClientRequestAreSynchronous(t *testing.T) {
	server := startEchoServer(t)
	client := connectTestClient(t, server, "sync-client")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	response, err := client.Request(ctx, []byte("hello"))
	if err != nil || response.Status != StatusOK || string(response.Payload) != "hello" {
		t.Fatalf("Client.Request = %+v, %v", response, err)
	}
	session, ok := client.CurrentSession()
	if !ok {
		t.Fatal("no current Session")
	}
	response, err = session.Request(ctx, []byte("fail"))
	if err != nil || response.Status != StatusFailed {
		t.Fatalf("peer failure status must be returned in Response: %+v, %v", response, err)
	}

	cancelled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := session.Request(cancelled, []byte("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ctx = %v; want context.Canceled", err)
	}
}

func TestClientSendMethodsUseCurrentSession(t *testing.T) {
	server := startEchoServer(t)
	client := connectTestClient(t, server, "send-client")

	done := make(chan Response, 1)
	if _, err := client.SendRequest([]byte("async"), func(response Response, err error) {
		if err != nil {
			t.Errorf("completion error: %v", err)
		}
		done <- response
	}); err != nil {
		t.Fatalf("Client.SendRequest: %v", err)
	}
	select {
	case response := <-done:
		if string(response.Payload) != "async" {
			t.Fatalf("payload = %q", response.Payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Completion not delivered")
	}
	if _, err := client.SendNoWait([]byte("event")); err != nil {
		t.Fatalf("Client.SendNoWait: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := client.SendNoWait([]byte("late")); !errors.Is(err, ErrClosed) {
		t.Fatalf("send after Stop = %v; want ErrClosed", err)
	}

	idle, err := NewClient(WithClientAddress(server.Addr().String()), WithClientSystemID("idle"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idle.Request(ctx, []byte("x")); !errors.Is(err, ErrNotBound) {
		t.Fatalf("send before Connect = %v; want ErrNotBound", err)
	}
}

func TestServerSessionLookup(t *testing.T) {
	server := startEchoServer(t)
	if _, ok := server.boundSession("east"); ok {
		t.Fatal("unknown SystemID must not resolve")
	}
	answered := make(chan string, 2)
	handlerFor := func(name string) ClientOption {
		return WithClientOnRequestHandler(func(session *Session, request Request) {
			answered <- name + ":" + string(request.Payload)
			_ = session.SendResponse(request.Sequence, nil, StatusOK)
		})
	}
	connectTestClient(t, server, "east", handlerFor("east"))
	connectTestClient(t, server, "west", handlerFor("west"))

	deadline := time.Now().Add(5 * time.Second)
	for len(server.boundSessions()) != 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(server.boundSessions()); got != 2 {
		t.Fatalf("Sessions() = %d; want 2", got)
	}
	east, ok := server.boundSession("east")
	if !ok || east.SystemID() != "east" {
		t.Fatalf("Session(east) = %v, %v", east, ok)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := east.Request(ctx, []byte("ping")); err != nil {
		t.Fatalf("Server-originated Request: %v", err)
	}
	if got := <-answered; got != "east:ping" {
		t.Fatalf("routed to %q", got)
	}
}

func hasServerListener(options []ServerOption) bool {
	var probe serverConfig
	for _, option := range options {
		if option.apply != nil {
			option.apply(&probe)
		}
	}
	return probe.listener != nil
}
