package gofirst

import (
	"context"
	"slices"
	"time"
)

type messageOwner struct {
	client                               *connectionClient
	reconnecting                         bool
	settings                             runtimeSettings
	handlers                             Handlers
	identity                             *ownerIdentity
	server                               bool
	used                                 Stats
	busy                                 int
	controlBytes                         int64
	readyApp, readyCompletion            []*bindEntry
	completionWorkers, completionRunning int
}

func newMessageOwner(settings runtimeSettings, handlers Handlers, server bool) *messageOwner {
	return &messageOwner{settings: settings, handlers: handlers, server: server, identity: &ownerIdentity{}}
}

type messageSession struct {
	used                          Stats
	pending                       map[uint32]*pendingRequest
	deadlines                     pendingDeadlines
	writeWake, timerWake          chan struct{}
	timerDeadline                 time.Time
	next                          uint32
	out, controls                 []*outgoingFrame
	busy                          busyQueue
	inbound                       []*incomingWork
	completed                     []*pendingRequest
	appReady, completionReady     bool
	appRunning, completionRunning int
	busyUsed                      int
	controlBytes                  int64
	busyBurst                     int
	opportunities                 int
	draining, unbindSent          bool
	unbindSequence                uint32
	lastActivity                  time.Time
	probeSequence                 uint32
	probeDeadline                 time.Time
}

type requestResult struct {
	response Response
	err      error
}

type pendingRequest struct {
	sequence                         uint32
	deadline                         time.Time
	deadlineIndex                    int
	max                              int
	async                            bool
	done                             Completion
	result                           chan requestResult
	value                            requestResult
	frame                            *outgoingFrame
	ctx                              context.Context
	stopCancel                       func() bool
	completed, reading, consumerDone bool
	credit                           int64
}

type outgoingFrame struct {
	bytes           []byte
	request         *pendingRequest // Only while a response-bearing request is queued.
	queued, writing bool
	kind            uint8
	closeAfter      bool
}

type incomingWork struct {
	payload  []byte
	sequence uint32
	token    ResponseToken
}

func ownerSendError(r *bindRegistry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return ErrStopped
	}
	if r.stopping {
		return ErrStopping
	}
	return ErrNotConnected
}

func ownerStats(r *bindRegistry) Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	var result Stats
	if r.messages != nil {
		result = r.messages.used
	}
	result.ActiveSessions = r.active
	result.PendingBinds = len(r.entries) - r.active
	return result
}

func connectionStats(c connection) Stats {
	if c.handle == nil {
		return Stats{}
	}
	c.handle.mu.Lock()
	entry, snapshot := c.handle.entry, c.handle.stats
	c.handle.mu.Unlock()
	if entry == nil {
		return snapshot
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.messages == nil {
		return Stats{}
	}
	return entry.messages.used
}

func (e *bindEntry) signalMessagesLocked() {
	if e.handle != nil && e.messages != nil {
		e.handle.mu.Lock()
		e.handle.stats = e.messages.used
		e.handle.mu.Unlock()
	}
	if m := e.messages; m != nil {
		if e.closed || len(m.out) != 0 || len(m.controls) != 0 || m.busy.count != 0 ||
			(m.draining && !m.unbindSent && len(m.pending) == 0 && m.opportunities == 0) {
			signalWake(m.writeWake)
		}
		deadline := e.nextTimerDeadlineLocked()
		if e.closed || !deadline.IsZero() && (m.timerDeadline.IsZero() || deadline.Before(m.timerDeadline)) {
			signalWake(m.timerWake)
		}
	}
	e.owner.signalLocked()
}

func selectedEntry(c connection, fence bool) (*bindEntry, error) {
	if c.handle == nil {
		return nil, ErrNotConnected
	}
	c.handle.mu.Lock()
	e := c.handle.entry
	c.handle.mu.Unlock()
	if e == nil {
		if fence {
			return nil, ErrConnectionChanged
		}
		return nil, ErrClosed
	}
	return e, nil
}

func (e *bindEntry) checkSendLocked(fence, reply bool) error {
	if e.internalCause != nil {
		return e.internalCause
	}
	r := e.owner
	if e.closed || !e.published || r.systems[e.info.Peer.SystemID] != e {
		if fence {
			return ErrConnectionChanged
		}
		return ErrClosed
	}
	if r.stopped {
		return ErrStopped
	}
	if !reply && (r.stopping || e.messages.draining) {
		return ErrStopping
	}
	return nil
}

func (e *bindEntry) releaseResponseLocked(p *pendingRequest) {
	// An error has no response for the consumer, but the reader may still own its buffer.
	if !p.reading && (p.consumerDone || p.value.err != nil) && p.credit != 0 {
		e.messages.used.ResponseBytes -= p.credit
		e.owner.messages.used.ResponseBytes -= p.credit
		p.credit = 0
	}
}

func (e *bindEntry) completeLocked(p *pendingRequest, response Response, cause error) {
	if p.completed {
		return
	}
	m, o := e.messages, e.owner.messages
	p.completed = true
	m.deadlines.remove(p)
	delete(m.pending, p.sequence)
	m.used.Pending--
	o.used.Pending--
	if p.stopCancel != nil {
		p.stopCancel()
		p.stopCancel = nil
	}
	p.ctx = nil
	p.frame.request = nil
	if cause != nil {
		state := Unknown
		if p.frame.queued {
			state = NotSent
			if i := slices.Index(m.out, p.frame); i == 0 {
				m.out[0] = nil
				m.out = m.out[1:]
			} else {
				m.out = slices.Delete(m.out, i, i+1)
			}
			e.releaseOutputLocked(p.frame, true)
		}
		cause = &RequestError{state, cause}
	}
	p.value = requestResult{response, cause}
	if cause != nil {
		e.releaseResponseLocked(p)
	}
	if p.async {
		m.completed = append(m.completed, p)
		e.readyCompletionLocked()
	} else {
		p.result <- p.value
	}
	e.signalMessagesLocked()
}

func (e *bindEntry) cancelRequest(p *pendingRequest, cause error) {
	e.mu.Lock()
	e.owner.mu.Lock()
	e.completeLocked(p, Response{}, cause)
	e.owner.mu.Unlock()
	e.mu.Unlock()
}

func (e *bindEntry) closeMessagesLocked(cause error) {
	if e.messages == nil {
		return
	}
	m, o := e.messages, e.owner.messages
	m.used.LastCloseCause, o.used.LastCloseCause = cause, cause
	for _, pending := range m.pending {
		e.completeLocked(pending, Response{}, cause)
	}
	for _, frame := range m.out {
		e.releaseOutputLocked(frame, true)
	}
	m.out = nil
	for _, frame := range m.controls {
		e.releaseOutputLocked(frame, true)
	}
	m.controls = nil
	// The in-flight Busy, if any, remains charged until its write ends.
	count := m.busy.count
	m.controlBytes -= int64(count) * 10
	o.controlBytes -= int64(count) * 10
	m.busyUsed -= count
	o.busy -= count
	m.busy = busyQueue{}
	m.opportunities = 0
	e.signalMessagesLocked()
}

func (e *bindEntry) finishConsumer(p *pendingRequest) {
	e.mu.Lock()
	r := e.owner
	r.mu.Lock()
	p.consumerDone = true
	e.releaseResponseLocked(p)
	if p.async {
		e.messages.used.AsyncSlots--
		r.messages.used.AsyncSlots--
		e.messages.completionRunning--
		r.messages.completionRunning--
		e.readyCompletionLocked()
	}
	e.signalMessagesLocked()
	r.mu.Unlock()
	e.mu.Unlock()
}

func waitOwnerChange(ctx context.Context, changed <-chan struct{}) error {
	select {
	case <-changed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
