package gofirst

import (
	"context"
	"errors"
)

func stopMessageOwner(ctx context.Context, r *bindRegistry, shutdown func()) error {
	r.mu.Lock()
	initiator := r.stopDone == nil
	if initiator {
		r.stopGraceDone = ctx.Done()
		r.stopDone = make(chan struct{})
		r.stopping = true
		r.setups++
		r.signalLocked()
		go runMessageStop(ctx, r, shutdown)
	}
	done := r.stopDone
	select {
	case <-done:
		err := r.stopErr
		r.mu.Unlock()
		return err
	default:
	}
	r.mu.Unlock()
	if initiator {
		<-done
		r.mu.Lock()
		err := r.stopErr
		r.mu.Unlock()
		return err
	}
	select {
	case <-done:
		r.mu.Lock()
		err := r.stopErr
		r.mu.Unlock()
		return err
	case <-ctx.Done():
		select {
		case <-done:
			r.mu.Lock()
			err := r.stopErr
			r.mu.Unlock()
			return err
		default:
			return ctx.Err()
		}
	}
}

func runMessageStop(ctx context.Context, r *bindRegistry, shutdown func()) {
	r.cancel()
	var result error
	for {
		r.mu.Lock()
		entries := make([]*bindEntry, 0, len(r.entries))
		for _, entry := range r.entries {
			entries = append(entries, entry)
		}
		r.mu.Unlock()
		for _, entry := range entries {
			entry.mu.Lock()
			r.mu.Lock()
			binding := !entry.published
			if entry.messages != nil && !entry.closed && !entry.messages.draining {
				entry.messages.draining = true
				entry.signalMessagesLocked()
			}
			r.mu.Unlock()
			entry.mu.Unlock()
			if binding {
				entry.finish(ErrStopping)
			}
		}
		r.mu.Lock()
		done := len(r.entries) == 0 && r.dials == 0 && r.acceptors == 0 && r.readers == 0 && r.writers == 0 && r.reconnects == 0 && r.timers == 0 && r.closing == 0 && r.setups == 1
		changed := r.changeLocked()
		r.mu.Unlock()
		if done {
			break
		}
		if err := waitOwnerChange(ctx, changed); err != nil {
			result = err
			break
		}
	}
	shutdown()
	// Cancellation ends graceful draining, not ownership of network work. In
	// particular, an entry may already be detached while its Close is running.
	// Join transport producers without waiting for application callbacks.
	for {
		r.mu.Lock()
		done := len(r.entries) == 0 && r.dials == 0 && r.acceptors == 0 && r.readers == 0 && r.writers == 0 && r.reconnects == 0 && r.timers == 0 && r.closing == 0 && r.setups == 1
		changed := r.changeLocked()
		r.mu.Unlock()
		if done {
			break
		}
		<-changed
	}
	r.mu.Lock()
	r.stopErr = result
	r.setups--
	close(r.stopDone)
	r.signalLocked()
	r.mu.Unlock()
}

func unbindConnection(ctx context.Context, conn connection) error {
	e, err := selectedEntry(conn, false)
	if err != nil {
		return err
	}
	e.mu.Lock()
	r := e.owner
	r.mu.Lock()
	if e.closed || e.messages == nil {
		r.mu.Unlock()
		e.mu.Unlock()
		return ErrClosed
	}
	e.messages.draining = true
	e.signalMessagesLocked()
	r.mu.Unlock()
	e.mu.Unlock()
	select {
	case <-e.done:
		e.mu.Lock()
		cause := e.messages.used.LastCloseCause
		e.mu.Unlock()
		if errors.Is(cause, ErrClosed) {
			return nil
		}
		return cause
	case <-ctx.Done():
		e.finish(ctx.Err())
		return ctx.Err()
	}
}
