package gofirst

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

// Optional per-owner timing dependencies are installed before use in tests.
// Production uses context-cancelable timers and rand/v2 without global state.
type reconnectTiming struct {
	wait   func(context.Context, time.Duration) error
	jitter func(int64) int64
}

func (r *bindRegistry) waitReconnect(delay time.Duration) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.reconnectTiming != nil {
		return r.reconnectTiming.wait(r.ctx, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-r.ctx.Done():
		return r.ctx.Err()
	}
}

func (r *bindRegistry) reconnectDelay(base time.Duration) time.Duration {
	n := int64(base - base/2)
	if r.reconnectTiming != nil {
		return base/2 + time.Duration(r.reconnectTiming.jitter(n))
	}
	return base/2 + time.Duration(rand.Int64N(n))
}

func reconnectable(cause error) bool {
	for _, terminal := range []error{ErrClosed, ErrStopped, ErrStopping, ErrInternal, ErrProtocol, ErrInvalidConfig, errBindRejected, errDuplicate} {
		if errors.Is(cause, terminal) {
			return false
		}
	}
	return true
}

func (r *bindRegistry) startReconnectLocked(cause error) {
	o := r.messages
	if o == nil || o.client == nil || !o.settings.reconnect.Enabled || o.reconnecting || r.stopping || r.stopped || !reconnectable(cause) {
		return
	}
	o.reconnecting = true
	r.reconnects++
	go r.runReconnect()
}

func (r *bindRegistry) runReconnect() {
	released := false
	defer func() {
		if released {
			return
		}
		r.mu.Lock()
		r.messages.reconnecting = false
		r.reconnects--
		r.signalLocked()
		r.mu.Unlock()
	}()
	o := r.messages
	base, maximum := *o.settings.reconnect.InitialDelay, *o.settings.reconnect.MaxDelay
	for {
		if err := r.waitReconnect(r.reconnectDelay(base)); err != nil {
			return
		}
		r.mu.Lock()
		if r.stopping || r.stopped {
			r.mu.Unlock()
			return
		}
		o.used.ReconnectAttempts++
		r.mu.Unlock()
		conn, err := o.client.connector.connectMode(r.ctx, true)
		if err == nil {
			// Transfer recovery ownership before a reader can observe immediate
			// EOF on the new generation and schedule its own recovery.
			r.mu.Lock()
			o.reconnecting = false
			r.reconnects--
			released = true
			r.signalLocked()
			r.mu.Unlock()
			startBoundControls(conn, o.settings.session)
			return
		}
		if r.ctx.Err() != nil || !reconnectable(err) {
			return
		}
		if base > maximum/2 {
			base = maximum
		} else {
			base *= 2
		}
	}
}
