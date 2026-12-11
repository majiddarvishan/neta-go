package core

import (
	"context"
	"time"
)

// idle reports whether no callback is running or queued in this pool.
func (p *callbackWorkerPool) idle() bool {
	if p == nil {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.activeCallbacks == 0 && p.readyCount == 0
}

func (d *ownerCallbackDispatcher) idle() bool {
	return d == nil || (d.application.idle() && d.completion.idle() && d.onClose.idle())
}

// waitIdle polls with a capped backoff. It is meant for shutdown paths, so
// it deliberately adds no bookkeeping to the callback hot path.
func (d *ownerCallbackDispatcher) waitIdle(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	delay := 100 * time.Microsecond
	for !d.idle() {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if delay < 10*time.Millisecond {
			delay *= 2
		}
	}
	return nil
}

// WaitCallbacks blocks until no Application, Completion or OnClose callback
// of this Client is running or queued, or ctx ends (returning ctx.Err()).
// Stop does not wait for user callbacks; call WaitCallbacks after Stop for a
// full drain before process exit. While the Client is still running, new
// traffic can start new callbacks after WaitCallbacks returns.
func (c *Client) WaitCallbacks(ctx context.Context) error {
	if c == nil {
		return nil
	}
	return c.callbacks.waitIdle(ctx)
}

// WaitCallbacks is the Server counterpart of Client.WaitCallbacks.
func (s *Server) WaitCallbacks(ctx context.Context) error {
	if s == nil {
		return nil
	}
	return s.callbacks.waitIdle(ctx)
}
