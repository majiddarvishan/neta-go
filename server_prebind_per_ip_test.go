package neta

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func waitPreBind(t *testing.T, server *Server, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for server.Stats().PreBindSessions != want {
		if time.Now().After(deadline) {
			t.Fatalf("PreBindSessions = %d; want %d", server.Stats().PreBindSessions, want)
		}
		time.Sleep(time.Millisecond)
	}
}

func expectClosedByServer(t *testing.T, conn net.Conn) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) && !isConnReset(err) {
		t.Fatalf("read on over-limit connection = %v; want EOF/reset", err)
	}
}

func isConnReset(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && !opErr.Timeout()
}

func TestServerPreBindPerIPLimit(t *testing.T) {
	server := startEchoServer(t, WithServerMaxPendingPreBindSessionsPerIP(1))
	first, err := net.Dial("tcp", server.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	waitPreBind(t, server, 1)

	second, err := net.Dial("tcp", server.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	expectClosedByServer(t, second)
	if got := server.Stats().PreBindSessions; got != 1 {
		t.Fatalf("PreBindSessions after over-limit connection = %d; want 1", got)
	}

	// A Bound client from the same IP does not hold a Pre-Bind slot.
	_ = first.Close()
	waitPreBind(t, server, 0)
	client := connectTestClient(t, server, "per-ip-client")
	_ = client
	// The server marks the Session Bound, and releases its Pre-Bind slot, only
	// after the Bind response has been written; the client can observe the
	// response first. Wait for the release before testing the freed slot.
	waitPreBind(t, server, 0)
	third, err := net.Dial("tcp", server.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	waitPreBind(t, server, 1)
}

func TestServerPreBindPerIPLimitValidation(t *testing.T) {
	_, err := NewServer(
		WithServerListenAddress("127.0.0.1:0"),
		WithServerMaxPendingPreBindSessions(4),
		WithServerMaxPendingPreBindSessionsPerIP(5),
	)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("per-IP limit above global limit = %v; want ErrInvalidConfig", err)
	}
}
