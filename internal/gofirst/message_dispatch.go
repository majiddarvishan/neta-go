package gofirst

import (
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func (e *bindEntry) readyApplicationLocked() {
	m, r := e.messages, e.owner
	if m == nil || m.appReady || e.boundPending || len(m.inbound) == 0 || m.appRunning >= r.messages.settings.session.ApplicationConcurrency {
		return
	}
	m.appReady = true
	r.messages.readyApp = append(r.messages.readyApp, e)
	r.startBoundWorkersLocked()
}

func (r *bindRegistry) runIncoming(entry *bindEntry) {
	entry.mu.Lock()
	r.mu.Lock()
	m := entry.messages
	if entry.boundPending || len(m.inbound) == 0 || m.appRunning >= r.messages.settings.session.ApplicationConcurrency {
		r.mu.Unlock()
		entry.mu.Unlock()
		return
	}
	work := m.inbound[0]
	m.inbound[0] = nil
	m.inbound = m.inbound[1:]
	n := int64(len(work.payload) + wire.HeaderSize)
	m.used.InboundQueueFrames--
	r.messages.used.InboundQueueFrames--
	m.used.InboundQueueBytes -= n
	r.messages.used.InboundQueueBytes -= n
	m.appRunning++
	r.applicationRunning++
	entry.readyApplicationLocked()
	// The entry can already be ready again before this claim counts as running.
	r.startBoundWorkersLocked()
	entry.signalMessagesLocked()
	r.mu.Unlock()
	entry.mu.Unlock()
	defer func() {
		entry.mu.Lock()
		r.mu.Lock()
		m.appRunning--
		r.applicationRunning--
		entry.releaseIncomingLocked(n, false)
		entry.readyApplicationLocked()
		entry.signalMessagesLocked()
		r.mu.Unlock()
		entry.mu.Unlock()
	}()
	token := work.token
	r.callbackCheckpoint("application.begin")
	r.messages.handlers.OnRequest(IncomingRequest{
		Conn: Connection{token.conn}, Sequence: work.sequence, Payload: work.payload,
		Reply: func(payload []byte, status Status) error { return respond(nil, token, payload, status) }, token: token,
	})
}

func (e *bindEntry) readyCompletionLocked() {
	m, r := e.messages, e.owner
	if m.completionReady || len(m.completed) == 0 || m.completionRunning >= r.messages.settings.session.CompletionConcurrency {
		return
	}
	m.completionReady = true
	r.messages.readyCompletion = append(r.messages.readyCompletion, e)
	r.startCompletionLocked()
}

func (r *bindRegistry) startCompletionLocked() {
	o := r.messages
	demand := o.completionRunning + len(o.readyCompletion)
	for o.completionWorkers < o.settings.workers.Completion && o.completionWorkers < demand {
		o.completionWorkers++
		go r.runCompletionWorker()
	}
	r.wakeCompletionLocked()
}

func (r *bindRegistry) wakeCompletionLocked() {
	if len(r.messages.readyCompletion) != 0 {
		signalWake(r.completionWake)
	}
}

func (r *bindRegistry) runCompletionWorker() {
	defer func() {
		r.mu.Lock()
		r.messages.completionWorkers--
		r.startCompletionLocked()
		r.signalLocked()
		r.mu.Unlock()
	}()
	idle := *r.messages.settings.workers.IdleTimeout
	deadline := time.Now().Add(idle)
	timer := time.NewTimer(idle)
	defer timer.Stop()
	for {
		r.mu.Lock()
		if len(r.messages.readyCompletion) != 0 {
			entry := r.messages.readyCompletion[0]
			r.messages.readyCompletion[0] = nil
			r.messages.readyCompletion = r.messages.readyCompletion[1:]
			entry.messages.completionReady = false
			r.wakeCompletionLocked()
			r.mu.Unlock()
			r.runCompletion(entry)
			deadline = time.Now().Add(idle)
			continue
		}
		if r.stopped || !time.Now().Before(deadline) {
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		timer.Reset(time.Until(deadline))
		select {
		case <-r.completionWake:
		case <-r.workerStop:
		case <-timer.C:
		}
	}
}

func (r *bindRegistry) runCompletion(entry *bindEntry) {
	entry.mu.Lock()
	r.mu.Lock()
	m := entry.messages
	if len(m.completed) == 0 || m.completionRunning >= r.messages.settings.session.CompletionConcurrency {
		r.mu.Unlock()
		entry.mu.Unlock()
		return
	}
	p := m.completed[0]
	m.completed[0] = nil
	m.completed = m.completed[1:]
	m.completionRunning++
	r.messages.completionRunning++
	entry.readyCompletionLocked()
	// The entry can already be ready again before this claim counts as running.
	r.startCompletionLocked()
	r.mu.Unlock()
	entry.mu.Unlock()
	defer entry.finishConsumer(p)
	r.callbackCheckpoint("completion.begin")
	p.done(p.value.response, p.value.err)
}
