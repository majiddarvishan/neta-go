package core

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestWaitCallbacksDrainsAfterStop(t *testing.T) {
	release := make(chan struct{})
	var finished atomic.Bool
	server := startEchoServer(t, withServerSessionOnRequest(func(session *Session, request Request) {
		<-release
		finished.Store(true)
	}))
	client := connectTestClient(t, server, "wait-client")
	if _, err := client.SendNoWait([]byte("slow")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for server.Stats().ApplicationWorkers.ActiveCallbacks == 0 {
		if time.Now().After(deadline) {
			t.Fatal("handler never started")
		}
		time.Sleep(time.Millisecond)
	}

	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := server.WaitCallbacks(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitCallbacks with running handler = %v; want DeadlineExceeded", err)
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()
	_ = client.Stop(stopCtx)
	_ = server.Stop(stopCtx)
	close(release)
	if err := server.WaitCallbacks(stopCtx); err != nil {
		t.Fatalf("WaitCallbacks after release = %v", err)
	}
	if !finished.Load() {
		t.Fatal("WaitCallbacks returned before the handler finished")
	}
	if err := client.WaitCallbacks(stopCtx); err != nil {
		t.Fatal(err)
	}
}
