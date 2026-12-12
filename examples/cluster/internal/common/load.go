package common

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/majiddarvishan/neta-go"
)

// LoadSpec describes one load run from one sender.
type LoadSpec struct {
	Count       int64         // Requests to send; 0 = until Duration or cancel
	Duration    time.Duration // 0 = until Count or cancel
	Inflight    int           // max outstanding Requests of this sender
	Rate        *atomic.Int64 // Requests/s for this sender, read per message; nil or <=0 = unlimited
	PayloadSize int
}

// SendFunc admits one asynchronous Request (Client.SendRequest or a
// Server.SendRequest bound to one SystemID).
type SendFunc func(payload []byte, completion neta.CompletionHandler) (uint32, error)

// LoadResult summarises a finished run.
type LoadResult struct {
	Sent    uint64
	Elapsed time.Duration
}

// RunLoad sends Requests with at most spec.Inflight outstanding, pacing to the
// rate when one is set, and returns after every admitted Request completed.
//
// Performance notes: one payload buffer is shared by all sends; SendRequest
// snapshots it, so nothing is allocated per message except the completion
// closure. Backpressure (ErrQueueFull, ErrCapacity) means the library's
// bounded queues are full: the sender pauses briefly and retries instead of
// spinning or growing memory.
func RunLoad(ctx context.Context, spec LoadSpec, send SendFunc, m *Metrics) LoadResult {
	if spec.Inflight <= 0 {
		spec.Inflight = 1
	}
	if spec.Duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, spec.Duration)
		defer cancel()
	}
	payload := make([]byte, spec.PayloadSize)
	for i := range payload {
		payload[i] = byte('a' + i%26)
	}
	slots := make(chan struct{}, spec.Inflight)
	var wg sync.WaitGroup
	start := time.Now()
	next := start
	var sent uint64
	for spec.Count == 0 || int64(sent) < spec.Count {
		select {
		case <-ctx.Done():
			wg.Wait()
			return LoadResult{Sent: sent, Elapsed: time.Since(start)}
		case slots <- struct{}{}:
		}
		if spec.Rate != nil {
			if rate := spec.Rate.Load(); rate > 0 {
				next = next.Add(time.Second / time.Duration(rate))
				if wait := time.Until(next); wait > 0 {
					time.Sleep(wait) // late sleeps are made up by the next messages
				} else if wait < -time.Second {
					next = time.Now() // do not burst after a long stall
				}
			} else {
				next = time.Now()
			}
		}
		begin := time.Now()
		wg.Add(1)
		_, err := send(payload, func(_ neta.Response, err error) {
			if err != nil {
				m.Failed.Add(1)
			} else {
				m.OK.Add(1)
				m.Latency.Record(time.Since(begin))
			}
			<-slots
			wg.Done()
		})
		if err == nil {
			sent++
			m.Sent.Add(1)
			continue
		}
		wg.Done()
		<-slots
		if errors.Is(err, neta.ErrQueueFull) || errors.Is(err, neta.ErrCapacity) {
			m.Backpressure.Add(1)
			pause(ctx, 200*time.Microsecond)
			continue
		}
		m.Rejected.Add(1)
		pause(ctx, 20*time.Millisecond) // e.g. not Bound yet: wait for reconnect
	}
	wg.Wait()
	return LoadResult{Sent: sent, Elapsed: time.Since(start)}
}

func pause(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// SendWithRetry calls send until it succeeds, fails with a non-backpressure
// error, or limit passes. Responses need this: a dropped Response leaves the
// peer waiting until its request timeout, so when the outgoing queue is
// momentarily full the handler waits a little instead of dropping it.
func SendWithRetry(send func() error, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		err := send()
		if err == nil || !(errors.Is(err, neta.ErrQueueFull) || errors.Is(err, neta.ErrCapacity)) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(100 * time.Microsecond)
	}
}
