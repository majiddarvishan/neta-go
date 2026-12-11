package core

import (
	"context"
	"testing"
	"time"
)

func TestStatsSnapshots(t *testing.T) {
	server := startEchoServer(t)
	client := connectTestClient(t, server, "stats-client")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for i := 0; i < 3; i++ {
		if _, err := client.Request(ctx, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}

	cs := client.Stats()
	if !cs.Bound || cs.Generation == 0 {
		t.Fatalf("client stats = %+v", cs)
	}
	if cs.ApplicationWorkers.MaxWorkers == 0 || cs.CompletionWorkers.CreatedWorkers == 0 {
		t.Fatalf("client pool stats = %+v", cs.OwnerStats)
	}

	deadline := time.Now().Add(5 * time.Second)
	var ss ServerStats
	for time.Now().Before(deadline) {
		if ss = server.Stats(); ss.BoundSessions == 1 && ss.OutstandingRequests == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if ss.BoundSessions != 1 || ss.PreBindSessions != 0 || ss.ApplicationWorkers.CreatedWorkers == 0 {
		t.Fatalf("server stats = %+v", ss)
	}

	session, _ := client.CurrentSession()
	st := session.Stats()
	if st.State != SessionStateBound || st.PendingRequests != 0 {
		t.Fatalf("session stats = %+v", st)
	}

	var nilSession *Session
	var nilClient *Client
	var nilServer *Server
	_ = nilSession.Stats()
	_ = nilClient.Stats()
	_ = nilServer.Stats()
}
