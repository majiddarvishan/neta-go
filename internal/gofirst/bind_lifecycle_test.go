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
	"sync/atomic"
	"testing"
	"time"
)

func phase2CallbackRegistry(t *testing.T, limits bindLimits, workers WorkerConfig, callback func(connectionInfo, error)) *bindRegistry {
	t.Helper()
	r, err := newCallbackBindRegistry(limits, workers, callback)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.stop()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.waitQuiescent(ctx); err != nil {
			t.Errorf("callback owner not quiescent: %v", err)
		}
	})
	return r
}

func phase2AwaitRegistry(t *testing.T, r *bindRegistry, condition func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		r.mu.Lock()
		done, changed := condition(), r.changeLocked()
		r.mu.Unlock()
		if done {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("registry condition not reached")
		}
	}
}

func TestPhase2CloseCallbackHoldsCreditUntilReturn(t *testing.T) {
	entered, release := make(chan connectionInfo, 1), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	r := phase2CallbackRegistry(t, bindLimits{closeSlots: 1}, WorkerConfig{Lifecycle: 1}, func(info connectionInfo, cause error) {
		if !errors.Is(cause, errClosed) {
			t.Errorf("close cause=%v", cause)
		}
		entered <- info
		<-release
	})
	first := phase2Publish(t, phase2Entry(t, r), "peer")
	first.close()
	info := phase2Receive(t, entered)
	if info.ID != first.info().ID || info.State != "closed" {
		t.Fatal("callback identity changed")
	}
	phase2Counts(t, r, 0, 0, 1)
	rejected := phase2Entry(t, r)
	if err := rejected.reserve(bindInfo{SystemID: "peer"}, false); !errors.Is(err, errCapacity) {
		t.Fatalf("callback did not retain close credit: %v", err)
	}
	rejected.finish(errCapacity)
	rejected.releaseProducer()
	unblock()
	phase2AwaitRegistry(t, r, func() bool { return r.closeUsed == 0 })
	phase2Publish(t, phase2Entry(t, r), "peer")
}

func TestPhase2StopDoesNotWaitForCloseCallback(t *testing.T) {
	entered, release := make(chan struct{}, 1), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	r := phase2CallbackRegistry(t, bindLimits{}, WorkerConfig{Lifecycle: 1}, func(connectionInfo, error) {
		entered <- struct{}{}
		<-release
	})
	phase2Publish(t, phase2Entry(t, r), "peer")
	stopped := make(chan struct{})
	go func() { r.stop(); close(stopped) }()
	phase2Receive(t, entered)
	phase2Receive(t, stopped)
	ctx, cancel := context.WithCancel(context.Background())
	canceled := make(chan error, 1)
	go func() { canceled <- r.waitQuiescent(ctx) }()
	cancel()
	if err := phase2Receive(t, canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait canceled incorrectly: %v", err)
	}
	waiting := make(chan error, 1)
	go func() { waiting <- r.waitQuiescent(context.Background()) }()
	select {
	case err := <-waiting:
		t.Fatalf("quiescence completed with running callback: %v", err)
	default:
	}
	unblock()
	if err := phase2Receive(t, waiting); err != nil {
		t.Fatal(err)
	}
	if err := r.waitQuiescent(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestPhase2LifecycleConcurrencyIsBounded(t *testing.T) {
	const count = 8
	var running, peak atomic.Int32
	entered := make(chan connectionID, count)
	finished := make(chan connectionID, count)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	r := phase2CallbackRegistry(t, bindLimits{closeSlots: count}, WorkerConfig{Lifecycle: 2}, func(info connectionInfo, _ error) {
		n := running.Add(1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		entered <- info.ID
		<-release
		running.Add(-1)
		finished <- info.ID
	})
	for i := 0; i < count; i++ {
		phase2Publish(t, phase2Entry(t, r), fmt.Sprintf("peer-%d", i)).close()
	}
	phase2Receive(t, entered)
	phase2Receive(t, entered)
	r.mu.Lock()
	workers, active, queued := r.lifecycleWorkers, r.lifecycleRunning, len(r.closeEvents)
	r.mu.Unlock()
	if workers != 2 || active != 2 || queued != count-2 || peak.Load() != 2 {
		t.Fatalf("workers/running/queued/peak=%d/%d/%d/%d", workers, active, queued, peak.Load())
	}
	unblock()
	seen := make(map[connectionID]bool)
	for i := 0; i < count; i++ {
		id := phase2Receive(t, finished)
		if seen[id] {
			t.Fatal("duplicate close callback")
		}
		seen[id] = true
	}
	phase2AwaitRegistry(t, r, func() bool { return r.closeUsed == 0 && r.lifecycleRunning == 0 })
	if peak.Load() != 2 {
		t.Fatal("Lifecycle exceeded worker limit")
	}
}

func TestPhase2DelayedCloseCallbackDoesNotRemoveReplacement(t *testing.T) {
	entered, release := make(chan connectionInfo, 2), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var r *bindRegistry
	r = phase2CallbackRegistry(t, bindLimits{closeSlots: 2}, WorkerConfig{Lifecycle: 1}, func(info connectionInfo, _ error) {
		_, _ = r.connection(info.Peer.SystemID)
		entered <- info
		<-release
	})
	old := phase2Publish(t, phase2Entry(t, r), "same")
	old.close()
	event := phase2Receive(t, entered)
	fresh := phase2Publish(t, phase2Entry(t, r), "same")
	old.close()
	unblock()
	phase2AwaitRegistry(t, r, func() bool { return r.closeUsed == 1 })
	got, ok := r.connection("same")
	if !ok || got.info().ID != fresh.info().ID || event.ID != old.info().ID || event.ID == fresh.info().ID {
		t.Fatal("late lifecycle callback changed replacement identity")
	}
}

func TestPhase2LifecycleWorkerRetiresAndRestarts(t *testing.T) {
	called := make(chan struct{}, 2)
	r := phase2CallbackRegistry(t, bindLimits{}, WorkerConfig{Lifecycle: 1, IdleTimeout: phase2Duration(5 * time.Millisecond)}, func(connectionInfo, error) { called <- struct{}{} })
	for i := 0; i < 2; i++ {
		phase2Publish(t, phase2Entry(t, r), "peer").close()
		phase2Receive(t, called)
		phase2AwaitRegistry(t, r, func() bool { return r.closeUsed == 0 && r.lifecycleWorkers == 0 })
	}
}

func TestPhase2CallbackGoexitReleasesCreditAndPreservesQueue(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	called := make(chan string, 2)
	r := phase2CallbackRegistry(t, bindLimits{}, WorkerConfig{Lifecycle: 1}, func(info connectionInfo, _ error) {
		called <- info.Peer.SystemID
		if info.Peer.SystemID == "exit" {
			close(entered)
			<-release
			runtime.Goexit()
		}
	})
	phase2Publish(t, phase2Entry(t, r), "exit").close()
	phase2Receive(t, entered)
	phase2Publish(t, phase2Entry(t, r), "next").close()
	unblock()
	if phase2Receive(t, called) != "exit" || phase2Receive(t, called) != "next" {
		t.Fatal("queued close work was lost after Goexit")
	}
	phase2AwaitRegistry(t, r, func() bool { return r.closeUsed == 0 })
}

func TestPhase2LifecycleCallbackPanicIsNotSwallowed(t *testing.T) {
	if os.Getenv("NETA_PHASE2_LIFECYCLE_PANIC") == "1" {
		r, err := newCallbackBindRegistry(bindLimits{}, WorkerConfig{}, func(connectionInfo, error) { panic("phase2 application panic") })
		if err != nil {
			t.Fatal(err)
		}
		phase2Publish(t, phase2Entry(t, r), "peer").close()
		select {}
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestPhase2LifecycleCallbackPanicIsNotSwallowed$")
	cmd.Env = append(os.Environ(), "NETA_PHASE2_LIFECYCLE_PANIC=1")
	output, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil || !strings.Contains(string(output), "phase2 application panic") {
		t.Fatalf("callback panic was swallowed or child stalled: error=%v output=%s", err, output)
	}
}

func TestPhase2LiveBindCloseCallbacksBothRoles(t *testing.T) {
	for _, version := range []protocolVersion{version1, version2} {
		t.Run(fmt.Sprintf("V%d", version), func(t *testing.T) {
			called := make(chan connectionInfo, 2)
			onClose := func(info connectionInfo, cause error) {
				if !errors.Is(cause, errClosed) {
					t.Errorf("unexpected close cause: %v", cause)
				}
				called <- info
			}
			serverOwner := phase2CallbackRegistry(t, bindLimits{}, WorkerConfig{}, onClose)
			clientOwner := phase2CallbackRegistry(t, bindLimits{}, WorkerConfig{}, onClose)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			cfg := phase2ServerConfig(t, nil)
			bound := make(chan bindResult, 1)
			go func() {
				socket, err := listener.Accept()
				if err != nil {
					bound <- bindResult{err: err}
					return
				}
				entry, err := serverOwner.begin(context.Background(), socket, cfg.bindTimeout)
				if err != nil {
					bound <- bindResult{err: err}
					return
				}
				conn, err := bindServer(entry, cfg)
				entry.releaseProducer()
				bound <- bindResult{conn, err}
			}()
			clientCfg := phase2ClientConfig(t, version, nil)
			clientCfg.address = listener.Addr().String()
			client := connector{owner: clientOwner, config: clientCfg}
			conn, err := client.connect(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			server := phase2Receive(t, bound)
			if server.err != nil {
				t.Fatal(server.err)
			}
			conn.close()
			server.conn.close()
			ids := map[connectionID]bool{conn.info().ID: true, server.conn.info().ID: true}
			for i := 0; i < 2; i++ {
				info := phase2Receive(t, called)
				if !ids[info.ID] || info.State != "closed" || info.Peer.Version != version {
					t.Fatalf("incorrect lifecycle identity: %+v", info)
				}
				delete(ids, info.ID)
			}
			phase2AwaitRegistry(t, serverOwner, func() bool { return serverOwner.closeUsed == 0 })
			phase2AwaitRegistry(t, clientOwner, func() bool { return clientOwner.closeUsed == 0 })
		})
	}
}

func TestPhase2RejectedBindDoesNotCallOnClose(t *testing.T) {
	var callbacks atomic.Int32
	r := phase2CallbackRegistry(t, bindLimits{}, WorkerConfig{}, func(connectionInfo, error) { callbacks.Add(1) })
	socket, peer := net.Pipe()
	defer peer.Close()
	cfg := phase2ServerConfig(t, func(context.Context, bindInfo) error { return errBindRejected })
	_, result := phase2Serve(t, r, socket, cfg)
	phase2SendBind(t, peer, version2, "rejected")
	if _, err := readBind(peer, 0x81); err != nil {
		t.Fatal(err)
	}
	if got := phase2Receive(t, result); !errors.Is(got.err, errBindRejected) {
		t.Fatalf("Bind rejection error=%v", got.err)
	}
	r.stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.waitQuiescent(ctx); err != nil || callbacks.Load() != 0 {
		t.Fatalf("rejected Bind produced a close callback: count=%d error=%v", callbacks.Load(), err)
	}
}

func TestPhase2NoCloseHandlerUsesNoCreditsOrWorkers(t *testing.T) {
	r := phase2CallbackRegistry(t, bindLimits{closeSlots: 1}, WorkerConfig{Lifecycle: 1}, nil)
	phase2Publish(t, phase2Entry(t, r), "a").close()
	phase2Publish(t, phase2Entry(t, r), "b").close()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closeUsed != 0 || r.lifecycleWorkers != 0 || len(r.closeEvents) != 0 {
		t.Fatal("nil OnClose created lifecycle work")
	}
}
