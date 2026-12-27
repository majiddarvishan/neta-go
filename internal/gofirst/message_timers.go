package gofirst

import (
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func (e *bindEntry) runMessageTimers() {
	defer func() { e.owner.mu.Lock(); e.owner.timers--; e.owner.signalLocked(); e.owner.mu.Unlock() }()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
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
		for _, p := range m.pending {
			if !now.Before(p.deadline) {
				m.used.RequestTimeouts++
				r.messages.used.RequestTimeouts++
				e.completeLocked(p, Response{}, ErrRequestTimeout)
			}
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
		wake := now.Add(24 * time.Hour)
		for _, p := range m.pending {
			if p.deadline.Before(wake) {
				wake = p.deadline
			}
		}
		if !m.probeDeadline.IsZero() && m.probeDeadline.Before(wake) {
			wake = m.probeDeadline
		}
		if !m.draining && idle > 0 && m.probeSequence == 0 && m.lastActivity.Add(idle).Before(wake) {
			wake = m.lastActivity.Add(idle)
		}
		changed := r.changed
		r.mu.Unlock()
		e.mu.Unlock()
		timer.Reset(time.Until(wake))
		select {
		case <-changed:
		case <-timer.C:
		}
	}
}
