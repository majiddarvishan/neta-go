package gofirst

import (
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func (e *bindEntry) nextTimerDeadlineLocked() time.Time {
	m, r := e.messages, e.owner
	var wake time.Time
	if len(m.deadlines) != 0 {
		wake = m.deadlines[0].deadline
	}
	if !m.probeDeadline.IsZero() && (wake.IsZero() || m.probeDeadline.Before(wake)) {
		wake = m.probeDeadline
	}
	idle := *r.messages.settings.session.EnquireIdle
	if !m.draining && idle > 0 && m.probeSequence == 0 {
		deadline := m.lastActivity.Add(idle)
		if wake.IsZero() || deadline.Before(wake) {
			wake = deadline
		}
	}
	return wake
}

func (e *bindEntry) timeoutRequestLocked(p *pendingRequest) {
	e.messages.used.RequestTimeouts++
	e.owner.messages.used.RequestTimeouts++
	e.completeLocked(p, Response{}, ErrRequestTimeout)
}

func (e *bindEntry) runMessageTimers() {
	defer func() { e.owner.mu.Lock(); e.owner.timers--; e.owner.signalLocked(); e.owner.mu.Unlock() }()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		e.mu.Lock()
		r := e.owner
		r.mu.Lock()
		if e.closed {
			r.mu.Unlock()
			e.mu.Unlock()
			return
		}
		m := e.messages
		now := time.Now()
		for len(m.deadlines) != 0 && !now.Before(m.deadlines[0].deadline) {
			e.timeoutRequestLocked(m.deadlines[0])
		}
		if !m.probeDeadline.IsZero() && !now.Before(m.probeDeadline) {
			r.mu.Unlock()
			e.mu.Unlock()
			e.finish(ErrRequestTimeout)
			return
		}
		idle := *r.messages.settings.session.EnquireIdle
		if !m.draining && idle > 0 && m.probeSequence == 0 && !now.Before(m.lastActivity.Add(idle)) {
			m.probeSequence = e.nextSequenceLocked()
			m.probeDeadline = now.Add(*r.messages.settings.session.EnquireTimeout)
			if err := e.controlLocked(wire.CommandEnquireLinkRequest, m.probeSequence, false, false); err != nil {
				r.mu.Unlock()
				e.mu.Unlock()
				e.finish(err)
				return
			}
		}
		wake := e.nextTimerDeadlineLocked()
		m.timerDeadline = wake
		r.mu.Unlock()
		e.mu.Unlock()
		var timeout <-chan time.Time
		if !wake.IsZero() {
			timer.Reset(time.Until(wake))
			timeout = timer.C
		}
		select {
		case <-m.timerWake:
		case <-e.done:
		case <-timeout:
		}
	}
}
