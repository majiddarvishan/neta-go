package gofirst

import (
	"sync"
	"testing"
)

func TestMessageWorkerWakeRelayAndDefinitiveStop(t *testing.T) {
	for _, group := range []string{"application", "completion", "lifecycle"} {
		t.Run(group, func(t *testing.T) {
			const workers = 3
			r := wakeTestRegistry(t)
			entered := make(chan struct{}, workers)
			var gates []func()
			t.Cleanup(func() {
				for _, release := range gates {
					release()
				}
				r.stop()
				phase2AwaitRegistry(t, r, func() bool {
					return r.applicationWorkers == 0 && r.messages.completionWorkers == 0 && r.lifecycleWorkers == 0
				})
			})
			var gate chan struct{}
			callback := func() { entered <- struct{}{}; <-gate }
			r.boundHandler = func(connection) { callback() }
			r.closeHandler = func(connectionInfo, error) { callback() }
			counts := func() (int, int) {
				switch group {
				case "application":
					return r.applicationWorkers, r.applicationRunning
				case "completion":
					return r.messages.completionWorkers, r.messages.completionRunning
				default:
					return r.lifecycleWorkers, r.lifecycleRunning
				}
			}
			batch := func() func() {
				t.Helper()
				gate = make(chan struct{})
				release := sync.OnceFunc(func() { close(gate) })
				gates = append(gates, release)
				r.mu.Lock()
				for i := 0; i < workers; i++ {
					switch group {
					case "application":
						e := &bindEntry{owner: r, handle: &connectionHandle{}, boundPending: true}
						r.boundEvents = append(r.boundEvents, e)
					case "completion":
						e := wakeTestEntry(r)
						p := &pendingRequest{async: true, completed: true, deadlineIndex: -1, done: func(Response, error) { callback() }}
						e.messages.completed = []*pendingRequest{p}
						e.messages.completionReady = true
						e.messages.used.AsyncSlots = 1
						r.messages.used.AsyncSlots++
						r.messages.readyCompletion = append(r.messages.readyCompletion, e)
					case "lifecycle":
						r.closeUsed++
						r.closeEvents = append(r.closeEvents, &closeEvent{owner: r})
					}
				}
				switch group {
				case "application":
					r.startBoundWorkersLocked()
				case "completion":
					r.startCompletionLocked()
				case "lifecycle":
					r.startCloseWorkersLocked()
				}
				r.mu.Unlock()
				for i := 0; i < workers; i++ {
					phase2Receive(t, entered)
				}
				return release
			}
			waitIdle := func() {
				t.Helper()
				phase2AwaitRegistry(t, r, func() bool { n, busy := counts(); return n == workers && busy == 0 })
			}
			batch()()
			waitIdle()
			r.cancel()
			select {
			case <-r.workerStop:
				t.Fatal("graceful owner cancellation became definitive worker stop")
			default:
			}
			batch()()
			waitIdle()
			r.stop()
			phase2AwaitRegistry(t, r, func() bool { n, busy := counts(); return n == 0 && busy == 0 })
			select {
			case <-r.workerStop:
			default:
				t.Fatal("definitive stop did not wake every idle worker")
			}
			batch()()
			phase2AwaitRegistry(t, r, func() bool { n, busy := counts(); return n == 0 && busy == 0 })
		})
	}
}
