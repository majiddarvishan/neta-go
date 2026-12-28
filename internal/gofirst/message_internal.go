package gofirst

import (
	"fmt"
	"net"
	"runtime/debug"
)

// internalIncident is captured only at boundaries which do not execute user
// callbacks and do not mutate shared accounting. Recovery while a partially
// updated queue is locked would not establish the integrity required by D-041.
// Keep stack data out of request errors; it belongs to the single report.
type internalIncident struct {
	cause              error
	stack              []byte
	registered, report bool
}

func captureInternal(work func() error) (err error, incident *internalIncident) {
	defer func() {
		if value := recover(); value != nil {
			cause, ok := value.(error)
			if ok {
				cause = fmt.Errorf("%w: %w", ErrInternal, cause)
			} else {
				cause = fmt.Errorf("%w: %v", ErrInternal, value)
			}
			incident = &internalIncident{cause: cause, stack: debug.Stack()}
			err = cause
		}
	}()
	err = work()
	return
}

// internalCheckpoint is an immutable, package-private fault-injection seam.
// Tests install it before starting the owner, never concurrently with use.
func (r *bindRegistry) internalCheckpoint(point string) {
	if r.internalTestHook != nil {
		r.internalTestHook(point)
	}
}

func (r *bindRegistry) registerInternalLocked(incident *internalIncident) {
	if incident.registered {
		return
	}
	incident.registered = true
	incident.report = r.messages != nil && r.messages.handlers.OnInternalError != nil
	if incident.report {
		r.internalReports++
		r.signalLocked()
	}
}

// containInternal runs outside entry/owner locks. The producer retains its own
// slot until this returns, including when a full report queue applies pressure.
// Register reporting responsibility before closing network producers so that
// WaitCallbacks cannot observe a gap between stopping and report publication.
func (r *bindRegistry) containInternal(e *bindEntry, scope ErrorScope, incident *internalIncident) {
	report := InternalError{Cause: incident.cause, Stack: incident.stack, Scope: scope}
	if e != nil {
		id := ConnectionID(e.id)
		report.ConnectionID = &id
	}
	r.mu.Lock()
	r.registerInternalLocked(incident)
	r.mu.Unlock()
	if scope == ScopeConnection && e != nil {
		e.finish(incident.cause)
	} else {
		r.stopCause(incident.cause)
	}
	if !incident.report {
		return
	}
	for {
		r.mu.Lock()
		if len(r.internalEvents) < r.limits.closeSlots {
			r.internalEvents = append(r.internalEvents, report)
			r.startCloseWorkersLocked()
			r.signalLocked()
			r.mu.Unlock()
			return
		}
		changed := r.changed
		r.mu.Unlock()
		<-changed
	}
}

// internalIO is restricted to frame-local transport work outside all runtime
// locks. It cannot cover application handlers or partially committed accounting.
func (e *bindEntry) internalIO(point string, work func() error) error {
	err, incident := captureInternal(func() error {
		e.owner.internalCheckpoint(point)
		return work()
	})
	if incident != nil {
		e.owner.containInternal(e, ScopeConnection, incident)
	}
	return err
}

// Accept belongs to the owner rather than any published session. No session
// locality can be established here, so its recovery stops the whole owner.
func (r *bindRegistry) acceptInternal(listener net.Listener) (socket net.Conn, err error) {
	err, incident := captureInternal(func() error {
		r.internalCheckpoint("owner.accept")
		var acceptErr error
		socket, acceptErr = listener.Accept()
		return acceptErr
	})
	if incident != nil {
		r.containInternal(nil, ScopeOwner, incident)
	}
	return socket, err
}

func (e *bindEntry) discardInternal(socket net.Conn, n int64) error {
	return e.internalIO("reader.discard", func() error { return discardMessage(socket, n) })
}

func (r *bindRegistry) deliverInternal(event InternalError) {
	defer func() {
		r.mu.Lock()
		r.internalReports--
		r.lifecycleRunning--
		r.signalLocked()
		r.mu.Unlock()
	}()
	// This is user code, deliberately outside every internal recovery boundary.
	r.messages.handlers.OnInternalError(event)
}
