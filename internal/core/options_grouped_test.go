package core

import (
	"errors"
	"testing"
	"time"
)

func TestGroupedWorkerOptions(t *testing.T) {
	defaults := defaultOwnerConfig()
	client, err := NewClient(
		WithClientAddress("127.0.0.1:1"),
		WithClientSystemID("grouped"),
		WithClientWorkers(WorkerLimits{Application: 7, OnClose: 3}),
		WithClientWorkerIdleGrace(2*time.Second),
	)
	if err != nil {
		t.Fatal(err)
	}
	got := client.config.owner
	if got.applicationWorkers != 7 || got.onCloseWorkers != 3 || got.completionWorkers != defaults.completionWorkers {
		t.Fatalf("workers = %d/%d/%d", got.applicationWorkers, got.completionWorkers, got.onCloseWorkers)
	}
	if got.applicationWorkerIdleGrace != 2*time.Second || got.completionWorkerIdleGrace != 2*time.Second || got.onCloseWorkerIdleGrace != 2*time.Second {
		t.Fatalf("idle grace not applied to all pools: %+v", got)
	}

	server, err := NewServer(
		WithServerListenAddress("127.0.0.1:0"),
		WithServerWorkers(WorkerLimits{Completion: 9}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if server.config.owner.completionWorkers != 9 || server.config.owner.applicationWorkers != defaults.applicationWorkers {
		t.Fatalf("server workers = %+v", server.config.owner)
	}

	_, err = NewServer(WithServerListenAddress("127.0.0.1:0"), WithServerWorkers(WorkerLimits{Application: maxApplicationWorkers + 1}))
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("out-of-range grouped limit = %v; want ErrInvalidConfig", err)
	}
	_, err = NewServer(WithServerListenAddress("127.0.0.1:0"), WithServerWorkerIdleGrace(0))
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("zero grouped idle grace = %v; want ErrInvalidConfig", err)
	}
}
