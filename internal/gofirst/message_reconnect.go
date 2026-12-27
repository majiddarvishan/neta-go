package gofirst

import (
	"errors"
	"math/rand/v2"
	"time"
)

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
		delay := base/2 + time.Duration(rand.Int64N(int64(base-base/2)))
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-r.ctx.Done():
			timer.Stop()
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
		if !reconnectable(err) {
			return
		}
		if base > maximum/2 {
			base = maximum
		} else {
			base *= 2
		}
	}
}
