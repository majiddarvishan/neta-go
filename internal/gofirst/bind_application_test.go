package gofirst

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func phase2ApplicationRegistry(t *testing.T, limits bindLimits, workers WorkerConfig, onBound func(connection), onClose func(connectionInfo, error)) *bindRegistry {
	t.Helper()
	settings, err := normalizeSettings(SessionConfig{}, OwnerLimits{}, workers, ReconnectConfig{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := newConfiguredBindRegistry(limits, settings, onBound, onClose)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.stop()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.waitQuiescent(ctx); err != nil {
			t.Errorf("application owner not quiescent: %v", err)
		}
	})
	return r
}

func TestPhase2BoundCallbacksRetainAdmissionAndWorkerLimits(t *testing.T) {
	const count = 6
	entered, finished := make(chan connectionID, count), make(chan connectionID, count)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	r := phase2ApplicationRegistry(t, bindLimits{maxPreBind: count}, WorkerConfig{Application: 2}, func(conn connection) {
		entered <- conn.info().ID
		<-release
		finished <- conn.info().ID
	}, nil)
	for i := 0; i < count; i++ {
		phase2Publish(t, phase2Entry(t, r), fmt.Sprintf("peer-%d", i)).close()
	}
	phase2Receive(t, entered)
	phase2Receive(t, entered)
	r.mu.Lock()
	pending, workers, running, queued := r.preBind, r.applicationWorkers, r.applicationRunning, len(r.boundEvents)
	r.mu.Unlock()
	if pending != count || workers != 2 || running != 2 || queued != count-2 {
		t.Fatalf("pending/workers/running/queued=%d/%d/%d/%d", pending, workers, running, queued)
	}
	socket, peer := net.Pipe()
	defer peer.Close()
	if _, err := r.begin(context.Background(), socket, time.Second); !errors.Is(err, errCapacity) {
		t.Fatalf("closed generations escaped OnBound admission accounting: %v", err)
	}
	unblock()
	seen := make(map[connectionID]bool)
	for i := 0; i < count; i++ {
		id := phase2Receive(t, finished)
		if seen[id] {
			t.Fatal("duplicate OnBound")
		}
		seen[id] = true
	}
	phase2AwaitRegistry(t, r, func() bool { return r.preBind == 0 && r.applicationRunning == 0 })
	phase2Publish(t, phase2Entry(t, r), "recovered").close()
	phase2Receive(t, finished)
}

func TestPhase2BoundCompletionDoesNotReleaseLiveHandoff(t *testing.T) {
	called := make(chan struct{}, 1)
	r := phase2ApplicationRegistry(t, bindLimits{maxPreBind: 1}, WorkerConfig{}, func(connection) { called <- struct{}{} }, nil)
	e := phase2Entry(t, r)
	if err := e.reserve(bindInfo{SystemID: "peer"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.publish(); err != nil {
		t.Fatal(err)
	}
	phase2Receive(t, called)
	phase2AwaitRegistry(t, r, func() bool { return r.applicationRunning == 0 })
	phase2Counts(t, r, 1, 1, 0)
	e.releaseProducer()
	e.releaseProducer()
	phase2Counts(t, r, 0, 1, 0)
}

func TestPhase2BoundCallbackStopAndLifecycleAreIndependent(t *testing.T) {
	entered, closed := make(chan connection, 1), make(chan connectionInfo, 1)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var r *bindRegistry
	r = phase2ApplicationRegistry(t, bindLimits{}, WorkerConfig{Application: 1, Lifecycle: 1}, func(conn connection) {
		_, _ = r.connection(conn.info().Peer.SystemID)
		entered <- conn
		<-release
	}, func(info connectionInfo, _ error) { closed <- info })
	conn := phase2Publish(t, phase2Entry(t, r), "peer")
	if phase2Receive(t, entered).info().ID != conn.info().ID {
		t.Fatal("OnBound received another generation")
	}
	stopped := make(chan struct{})
	go func() { r.stop(); close(stopped) }()
	phase2Receive(t, stopped)
	if phase2Receive(t, closed).ID != conn.info().ID {
		t.Fatal("OnClose was blocked by Application work")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.waitQuiescent(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait ignored running OnBound: %v", err)
	}
	unblock()
}

func TestPhase2BoundWorkerRetiresAndRecoversFromGoexit(t *testing.T) {
	called := make(chan string, 3)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	r := phase2ApplicationRegistry(t, bindLimits{}, WorkerConfig{Application: 1, IdleTimeout: phase2Duration(5 * time.Millisecond)}, func(conn connection) {
		name := conn.info().Peer.SystemID
		called <- name
		if name == "exit" {
			close(entered)
			<-release
			runtime.Goexit()
		}
	}, nil)
	phase2Publish(t, phase2Entry(t, r), "exit").close()
	phase2Receive(t, entered)
	phase2Publish(t, phase2Entry(t, r), "queued").close()
	unblock()
	if phase2Receive(t, called) != "exit" || phase2Receive(t, called) != "queued" {
		t.Fatal("Goexit lost queued OnBound")
	}
	phase2AwaitRegistry(t, r, func() bool { return r.preBind == 0 && r.applicationWorkers == 0 })
	phase2Publish(t, phase2Entry(t, r), "restart").close()
	if phase2Receive(t, called) != "restart" {
		t.Fatal("idle Application worker did not restart")
	}
}

func TestPhase2BoundCallbackPanicIsNotSwallowed(t *testing.T) {
	if os.Getenv("NETA_PHASE2_BOUND_PANIC") == "1" {
		r := phase2ApplicationRegistry(t, bindLimits{}, WorkerConfig{}, func(connection) { panic("phase2 bound application panic") }, nil)
		phase2Publish(t, phase2Entry(t, r), "peer")
		select {}
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestPhase2BoundCallbackPanicIsNotSwallowed$")
	cmd.Env = append(os.Environ(), "NETA_PHASE2_BOUND_PANIC=1")
	output, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil || !strings.Contains(string(output), "phase2 bound application panic") {
		t.Fatalf("OnBound panic swallowed or child stalled: error=%v output=%s", err, output)
	}
}

func TestPhase2NoBoundHandlerCreatesNoApplicationWork(t *testing.T) {
	r := phase2ApplicationRegistry(t, bindLimits{maxPreBind: 1}, WorkerConfig{}, nil, nil)
	phase2Publish(t, phase2Entry(t, r), "a").close()
	phase2Publish(t, phase2Entry(t, r), "b").close()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.preBind != 0 || r.applicationWorkers != 0 || len(r.boundEvents) != 0 {
		t.Fatal("nil OnBound created work or retained admission")
	}
}
