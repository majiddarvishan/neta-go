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
	scope              ErrorScope
}

// internalFault marks an internal invariant failure whose connection locality
// cannot be certified. Raise it only at a recoverable boundary after releasing
// locks; it never promises repair of arbitrary corrupted runtime memory.
type internalFault struct{ cause error }

func (f internalFault) Error() string { return f.cause.Error() }
func (f internalFault) Unwrap() error { return f.cause }

func (r *bindRegistry) callbackCheckpoint(point string) {
	if r.callbackTestHook != nil {
		r.callbackTestHook(point)
	}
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
			if _, shared := value.(internalFault); shared {
				incident.scope = ScopeOwner
			}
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

// internalReport retains the producing generation's admission credit. The
// bounded waiting sources replace blocked transport goroutines; Lifecycle moves
// their reports into the CloseSlots-sized queue as it takes work. No goroutine
// is created for a report and network Stop never joins report delivery.
type internalReport struct {
	event  InternalError
	source *bindEntry
}

func (e *bindEntry) releaseInternalSourceLocked() {
	if e.internalCredit && e.internalClosed && e.producerDone && e.internalActive == 0 && e.internalPending == 0 {
		e.internalCredit = false
		e.owner.internalSources--
	}
}

func (r *bindRegistry) registerInternalLocked(e *bindEntry, incident *internalIncident) {
	if incident.registered {
		return
	}
	incident.registered = true
	incident.report = r.messages != nil && r.messages.handlers.OnInternalError != nil
	if incident.report {
		r.internalReports++
		if e != nil {
			e.internalPending++
		}
		r.signalLocked()
	}
}

func (r *bindRegistry) fillInternalLocked() {
	for len(r.internalEvents) < r.limits.closeSlots && len(r.internalWaiting) != 0 {
		event := r.internalWaiting[0]
		r.internalWaiting[0] = nil
		r.internalWaiting = r.internalWaiting[1:]
		r.internalEvents = append(r.internalEvents, event)
	}
}

// Register before detaching the network. A source cannot be reused until its
// reports and in-flight safe operations finish, even across repeated generations.
// The only entry lanes are Bind, Reader, Writer and serialized Reply;
// after the first incident no new safe operation on that entry can start.
func (r *bindRegistry) containInternal(e *bindEntry, scope ErrorScope, incident *internalIncident) {
	if incident.scope == ScopeOwner {
		scope = ScopeOwner
	}
	report := InternalError{Cause: incident.cause, Stack: incident.stack, Scope: scope}
	if e != nil {
		id := ConnectionID(e.id)
		report.ConnectionID = &id
		e.mu.Lock()
	}
	r.mu.Lock()
	r.registerInternalLocked(e, incident)
	if e != nil && e.internalCause == nil {
		e.internalCause = incident.cause
	}
	r.mu.Unlock()
	if e != nil {
		e.mu.Unlock()
	}
	if scope == ScopeConnection && e != nil {
		e.finish(incident.cause)
	} else {
		r.stopCause(incident.cause)
	}
	if !incident.report {
		return
	}
	r.mu.Lock()
	r.internalWaiting = append(r.internalWaiting, &internalReport{event: report, source: e})
	r.fillInternalLocked()
	r.startCloseWorkersLocked()
	r.signalLocked()
	r.mu.Unlock()
}

// internalIO is restricted to frame-local transport work outside all runtime
// locks. It cannot cover application handlers or partially committed accounting.
func (e *bindEntry) internalIO(point string, work func() error) error {
	e.mu.Lock()
	r := e.owner
	r.mu.Lock()
	err := e.internalCause
	if err == nil && r.stopped {
		err = r.terminalCause
		if err == nil {
			err = ErrClosed
		}
	}
	if err == nil && e.closed {
		err = ErrClosed
		if e.messages != nil && e.messages.used.LastCloseCause != nil {
			err = e.messages.used.LastCloseCause
		}
	}
	if err != nil {
		r.mu.Unlock()
		e.mu.Unlock()
		return err
	}
	e.internalActive++
	r.mu.Unlock()
	e.mu.Unlock()
	defer func() {
		r.mu.Lock()
		e.internalActive--
		e.releaseInternalSourceLocked()
		r.signalLocked()
		r.mu.Unlock()
	}()
	return e.internalIOWork(point, work)
}

// internalIOWork requires a registered internalActive operation and no runtime
// locks. The caller must retire the operation after its work and local cleanup.
func (e *bindEntry) internalIOWork(point string, work func() error) error {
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

func (r *bindRegistry) deliverInternal(report *internalReport) {
	defer func() {
		r.mu.Lock()
		r.internalReports--
		if report.source != nil {
			report.source.internalPending--
			report.source.releaseInternalSourceLocked()
		}
		r.lifecycleRunning--
		r.signalLocked()
		r.mu.Unlock()
	}()
	// This is user code, deliberately outside every internal recovery boundary.
	r.callbackCheckpoint("report.begin")
	r.messages.handlers.OnInternalError(report.event)
}
