package gofirst

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func TestMessageWorkerHandoffRechecksDemand(t *testing.T) {
	for _, group := range []string{"application", "completion"} {
		t.Run(group, func(t *testing.T) {
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			entered := make(chan uint32, 2)
			r := phase5New(t, "client", phase5Config{
				workers:  WorkerConfig{Application: 2, Completion: 2},
				session:  SessionConfig{ApplicationConcurrency: 2, CompletionConcurrency: 2},
				handlers: Handlers{OnRequest: func(req IncomingRequest) { entered <- req.Sequence; <-gate }},
			})
			peer, conn := r.open(t, "handoff")
			phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.applicationRunning == 0 && len(r.registry.boundEvents) == 0 })
			entry := phase4ConcurrencyEntry(conn)
			var sequences [2]uint32
			if group == "completion" {
				for i := range sequences {
					if err := conn.RequestAsync(context.Background(), []byte("request"), func(response Response, err error) {
						if err != nil {
							entered <- 0
							return
						}
						entered <- response.Sequence
						<-gate
					}, WithMaxResponseBytes(16)); err != nil {
						t.Fatal(err)
					}
					sequences[i] = phase3ReadWire(t, peer).Header.Sequence
				}
			} else {
				sequences = [2]uint32{71, 72}
			}
			entry.mu.Lock()
			locked := true
			defer func() {
				if locked {
					entry.mu.Unlock()
				}
			}()
			enqueue := func(sequence uint32) {
				r.registry.mu.Lock()
				defer r.registry.mu.Unlock()
				if group == "completion" {
					p := entry.messages.pending[sequence]
					if p == nil {
						t.Fatal("missing accepted request")
					}
					entry.completeLocked(p, Response{Sequence: sequence}, nil)
					return
				}
				if err := entry.reserveIncomingLocked(wire.HeaderSize + 1); err != nil {
					t.Fatal(err)
				}
				entry.messages.opportunities++
				token := ResponseToken{conn: conn.conn, owner: r.registry.messages.identity, sequence: sequence, credit: &replyCredit{}}
				entry.messages.inbound = append(entry.messages.inbound, &incomingWork{payload: []byte{1}, sequence: sequence, token: token})
				entry.readyApplicationLocked()
			}
			enqueue(sequences[0])
			// Holding entry.mu parks the worker after the owner queue pop but
			// before its running charge. All queue observations use owner.mu.
			deadline := time.Now().Add(5 * time.Second)
			for {
				r.registry.mu.Lock()
				popped := !entry.messages.appReady && len(r.registry.messages.readyApp) == 0 && r.registry.applicationRunning == 0
				workers := r.registry.applicationWorkers
				if group == "completion" {
					popped = !entry.messages.completionReady && len(r.registry.messages.readyCompletion) == 0 && r.registry.messages.completionRunning == 0
					workers = r.registry.messages.completionWorkers
				}
				r.registry.mu.Unlock()
				if popped {
					if workers != 1 {
						t.Fatalf("handoff did not start with one worker: %d", workers)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("worker did not reach the handoff barrier")
				}
				runtime.Gosched()
			}
			enqueue(sequences[1])
			entry.mu.Unlock()
			locked = false
			seen := map[uint32]bool{}
			for i := 0; i < 2; i++ {
				select {
				case sequence := <-entered:
					if sequence == 0 || seen[sequence] {
						t.Fatalf("invalid or duplicate callback: %d", sequence)
					}
					seen[sequence] = true
				case <-time.After(time.Second):
					t.Fatal("ready work stranded behind the first callback")
				}
			}
			if !seen[sequences[0]] || !seen[sequences[1]] {
				t.Fatalf("callback identity changed: %v", seen)
			}
			r.registry.mu.Lock()
			workers, running := r.registry.applicationWorkers, r.registry.applicationRunning
			if group == "completion" {
				workers, running = r.registry.messages.completionWorkers, r.registry.messages.completionRunning
			}
			r.registry.mu.Unlock()
			if workers != 2 || running != 2 {
				t.Fatalf("worker bounds/overlap changed: workers=%d running=%d", workers, running)
			}
			release()
			phase2AwaitRegistry(t, r.registry, func() bool {
				return r.registry.applicationRunning == 0 && r.registry.messages.completionRunning == 0 && r.registry.messages.used.AsyncSlots == 0 && r.registry.messages.used.ApplicationBytes == 0
			})
			phase3AssertNoCredits(t, conn.Stats())
			phase3AssertNoCredits(t, r.stats())
		})
	}
}
