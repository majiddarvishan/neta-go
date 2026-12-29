package gofirst

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func responseLimit(opts []RequestOption) (int, error) {
	if len(opts) > 1 {
		return 0, fmt.Errorf("%w: repeated response limit", ErrInvalidArgument)
	}
	if len(opts) == 0 {
		return wire.MaxBodySize, nil
	}
	if opts[0].max < 1 || opts[0].max > wire.MaxBodySize {
		return 0, fmt.Errorf("%w: response limit", ErrInvalidArgument)
	}
	return opts[0].max, nil
}

func requestOn(ctx context.Context, conn connection, payload []byte, done Completion, async, fence bool, opts ...RequestOption) (Response, error) {
	max, err := responseLimit(opts)
	if err == nil && async && done == nil {
		err = ErrInvalidArgument
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return Response{}, &RequestError{NotSent, err}
	}
	e, err := selectedEntry(conn, fence)
	if err != nil {
		return Response{}, &RequestError{NotSent, err}
	}
	if e.owner.beforeAdmission != nil {
		e.owner.beforeAdmission()
	}
	e.mu.Lock()
	r := e.owner
	r.mu.Lock()
	err = e.checkSendLocked(fence, false)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil && e.messages == nil {
		err = ErrNotConnected
	}
	if err == nil && r.messages.server && e.info.Peer.BindType == wire.BindUniDirectional {
		err = ErrProtocol
	}
	if err == nil {
		err = e.outputCapacityLocked(len(payload), true, async, max)
	}
	if err != nil {
		if e.messages != nil {
			e.messages.used.AdmissionRejected++
			r.messages.used.AdmissionRejected++
		}
		r.mu.Unlock()
		e.mu.Unlock()
		return Response{}, &RequestError{NotSent, err}
	}
	sequence := e.nextSequenceLocked()
	frameBytes, err := wire.EncodeStreamRequest(sequence, payload)
	if err != nil {
		r.mu.Unlock()
		e.mu.Unlock()
		return Response{}, &RequestError{NotSent, ErrInvalidArgument}
	}
	p := &pendingRequest{sequence: sequence, max: max, async: async, done: done, ctx: ctx,
		result: make(chan requestResult, 1), deadline: time.Now().Add(*r.messages.settings.session.RequestTimeout), deadlineIndex: -1, credit: int64(max + wire.HeaderSize)}
	frame := &outgoingFrame{bytes: frameBytes, queued: true, request: p}
	p.frame = frame
	m, o := e.messages, r.messages
	m.pending[sequence] = p
	m.deadlines.add(p)
	m.used.Pending++
	o.used.Pending++
	m.used.ResponseBytes += p.credit
	o.used.ResponseBytes += p.credit
	if async {
		m.used.AsyncSlots++
		o.used.AsyncSlots++
	}
	e.acceptOutputLocked(frame)
	p.stopCancel = context.AfterFunc(ctx, func() { e.cancelRequest(p, ctx.Err()) })
	e.signalMessagesLocked()
	r.mu.Unlock()
	e.mu.Unlock()
	if async {
		return Response{}, nil
	}
	result := <-p.result
	e.finishConsumer(p)
	return result.response, result.err
}

func (e *bindEntry) nextSequenceLocked() uint32 {
	for {
		e.messages.next++
		seq := e.messages.next
		if seq != 0 && e.messages.pending[seq] == nil && seq != e.messages.probeSequence && seq != e.messages.unbindSequence {
			return seq
		}
	}
}

func (e *bindEntry) outputCapacityLocked(payload int, pending, async bool, max int) error {
	if payload > wire.MaxBodySize {
		return ErrInvalidArgument
	}
	m, o := e.messages, e.owner.messages
	s, l := o.settings.session, o.settings.owner
	n := int64(payload + wire.HeaderSize)
	if m.used.OutboundQueueFrames >= s.OutboundQueueFrames || o.used.OutboundQueueFrames >= l.OutboundQueueFrames ||
		m.used.OutboundQueueBytes+n > s.OutboundQueueBytes || o.used.OutboundQueueBytes+n > l.OutboundQueueBytes ||
		m.used.ApplicationBytes+n > s.ApplicationBytes || o.used.ApplicationBytes+n > l.ApplicationBytes {
		return ErrCapacity
	}
	if pending && (m.used.Pending >= s.Pending || o.used.Pending >= l.Pending ||
		m.used.ResponseBytes+int64(max+wire.HeaderSize) > s.ResponseBytes || o.used.ResponseBytes+int64(max+wire.HeaderSize) > l.ResponseBytes) {
		return ErrCapacity
	}
	if async && (m.used.AsyncSlots >= s.AsyncSlots || o.used.AsyncSlots >= l.AsyncSlots) {
		return ErrCapacity
	}
	return nil
}

func (e *bindEntry) acceptOutputLocked(frame *outgoingFrame) {
	m, o := e.messages, e.owner.messages
	n := int64(len(frame.bytes))
	m.out = append(m.out, frame)
	m.used.OutboundQueueFrames++
	o.used.OutboundQueueFrames++
	m.used.OutboundQueueBytes += n
	o.used.OutboundQueueBytes += n
	m.used.ApplicationBytes += n
	o.used.ApplicationBytes += n
}

func (e *bindEntry) releaseOutputLocked(frame *outgoingFrame, discard bool) {
	m, o := e.messages, e.owner.messages
	n := int64(len(frame.bytes))
	if frame.kind != 0 {
		if !discard {
			return
		}
		m.controlBytes -= n
		o.controlBytes -= n
		if frame.kind == 2 {
			m.busyUsed--
			o.busy--
		}
		frame.bytes = nil
		return
	}
	if frame.queued {
		m.used.OutboundQueueFrames--
		o.used.OutboundQueueFrames--
		m.used.OutboundQueueBytes -= n
		o.used.OutboundQueueBytes -= n
		frame.queued = false
	}
	if discard {
		m.used.ApplicationBytes -= n
		o.used.ApplicationBytes -= n
		frame.bytes = nil
	}
}

func oneWayOn(conn connection, payload []byte, fence bool) error {
	e, err := selectedEntry(conn, fence)
	if err != nil {
		return err
	}
	if e.owner.beforeAdmission != nil {
		e.owner.beforeAdmission()
	}
	e.mu.Lock()
	r := e.owner
	r.mu.Lock()
	defer e.mu.Unlock()
	defer r.mu.Unlock()
	if err := e.checkSendLocked(fence, false); err != nil {
		return err
	}
	if e.messages == nil {
		return ErrNotConnected
	}
	if r.messages.server && e.info.Peer.BindType == wire.BindUniDirectional {
		return ErrProtocol
	}
	if err := e.outputCapacityLocked(len(payload), false, false, 0); err != nil {
		return err
	}
	bytes, err := wire.EncodeStreamRequest(e.nextSequenceLocked(), payload)
	if err != nil {
		return ErrInvalidArgument
	}
	e.acceptOutputLocked(&outgoingFrame{bytes: bytes, queued: true})
	e.signalMessagesLocked()
	return nil
}

func respond(owner *bindRegistry, token ResponseToken, payload []byte, status Status) error {
	if status == StatusBusy {
		return ErrProtocol
	}
	if token.owner == nil || token.credit == nil || token.sequence == 0 {
		return ErrInvalidToken
	}
	if owner != nil && (owner.messages == nil || owner.messages.identity != token.owner) {
		return ErrInvalidToken
	}
	e, err := selectedEntry(token.conn, false)
	if err != nil {
		return err
	}
	var replyIncident *internalIncident
	defer func() {
		if replyIncident != nil {
			e.owner.containInternal(e, ScopeConnection, replyIncident)
		}
	}()
	e.mu.Lock()
	r := e.owner
	r.mu.Lock()
	defer e.mu.Unlock()
	defer r.mu.Unlock()
	if r.messages == nil || r.messages.identity != token.owner {
		return ErrInvalidToken
	}
	if err := e.checkSendLocked(false, true); err != nil {
		return err
	}
	if e.messages.unbindSent {
		return ErrClosed
	}
	if err := e.outputCapacityLocked(len(payload), false, false, 0); err != nil {
		return err
	}
	var bytes []byte
	var incident *internalIncident
	err, incident = captureInternal(func() error {
		r.internalCheckpoint("reply.encode")
		var encodeErr error
		bytes, encodeErr = wire.EncodeStreamResponse(token.sequence, wire.CommandStatus(status), payload)
		return encodeErr
	})
	if incident != nil {
		// Unlock before containment/reporting; no credits or queues have changed.
		// The outer defer is registered before the unlock defers below.
		e.internalCause = incident.cause
		r.registerInternalLocked(e, incident)
		replyIncident = incident
		return err
	}
	if err != nil {
		return ErrInvalidArgument
	}
	// Stop may expire during encoding, before teardown can acquire the locks.
	select {
	case <-r.stopGraceDone:
		return ErrStopping
	default:
	}
	e.acceptOutputLocked(&outgoingFrame{bytes: bytes, queued: true})
	if token.credit.consumed.CompareAndSwap(false, true) {
		e.messages.opportunities--
	}
	e.signalMessagesLocked()
	return nil
}

func (e *bindEntry) controlLocked(command wire.CommandID, sequence uint32, busy, closeAfter bool) error {
	m, o := e.messages, e.owner.messages
	s, l := o.settings.session, o.settings.owner
	if busy && (m.busyUsed >= s.BusySlots || o.busy >= l.BusySlots || m.controlBytes+10 > s.ControlBytes || o.controlBytes+10 > l.ControlBytes) {
		m.used.BusyDropped++
		o.used.BusyDropped++
		return nil
	}
	if m.controlBytes+10 > s.ControlBytes || o.controlBytes+10 > l.ControlBytes {
		return ErrCapacity
	}
	if busy {
		// Bodyless Busy needs only a sequence until Writer selects it. Charge
		// queued and in-flight rejections independently of normal output.
		limit := min(s.BusySlots, l.BusySlots)
		m.busy.push(sequence, limit)
		m.busyUsed++
		o.busy++
		m.controlBytes += 10
		o.controlBytes += 10
		e.signalMessagesLocked()
		return nil
	}
	bytes, err := wire.EncodeFrame(command, wire.StatusOK, sequence, nil)
	if err != nil {
		return err
	}
	m.controlBytes += 10
	o.controlBytes += 10
	frame := &outgoingFrame{bytes: bytes, kind: 1, closeAfter: closeAfter}
	m.controls = append(m.controls, frame)
	e.signalMessagesLocked()
	return nil
}

func (e *bindEntry) writeMessages(socket net.Conn) {
	r := e.owner
	defer func() { r.mu.Lock(); r.writers--; r.signalLocked(); r.mu.Unlock() }()
	// Carry the accounting locks into the next selection, never across I/O or wait.
	e.mu.Lock()
	r.mu.Lock()
	for {
		m := e.messages
		if e.closed || e.internalCause != nil || r.stopped {
			r.mu.Unlock()
			e.mu.Unlock()
			return
		}
		now := time.Now()
		if m.draining && !m.unbindSent && len(m.out) == 0 && len(m.pending) == 0 && m.opportunities == 0 {
			m.unbindSequence = e.nextSequenceLocked()
			if err := e.controlLocked(wire.CommandUnbindRequest, m.unbindSequence, false, false); err != nil {
				r.mu.Unlock()
				e.mu.Unlock()
				e.finish(err)
				return
			}
			m.unbindSent = true
			m.probeDeadline = now.Add(*r.messages.settings.session.UnbindTimeout)
		}
		var frame *outgoingFrame
		switch {
		case len(m.controls) > 0:
			frame = m.controls[0]
			m.controls[0] = nil
			m.controls = m.controls[1:]
		case m.busy.count > 0 && (m.busyBurst < r.messages.settings.session.BusyBurst || len(m.out) == 0):
			sequence := m.busy.pop()
			bytes, _ := wire.EncodeFrame(wire.CommandStreamResponse, 0xfe, sequence, nil)
			frame = &outgoingFrame{bytes: bytes, kind: 2}
			// Saturate even with no normal output, avoiding overflow after a
			// long rejection stream. Controls never reset this counter.
			if m.busyBurst < r.messages.settings.session.BusyBurst {
				m.busyBurst++
			}
		case len(m.out) > 0:
			frame = m.out[0]
			// The timer and context callback may still be waiting for these locks.
			if p := frame.request; p != nil {
				if err := p.ctx.Err(); err != nil {
					e.completeLocked(p, Response{}, err)
					continue
				}
				if !now.Before(p.deadline) {
					e.timeoutRequestLocked(p)
					continue
				}
				frame.request = nil
				p.ctx = nil
			}
			m.out[0] = nil
			m.out = m.out[1:]
			m.busyBurst = 0
		}
		if frame == nil {
			r.mu.Unlock()
			e.mu.Unlock()
			select {
			case <-m.writeWake:
			case <-r.workerStop:
			case <-e.done:
			}
			e.mu.Lock()
			r.mu.Lock()
			continue
		}
		e.releaseOutputLocked(frame, false)
		frame.writing = true
		e.internalActive++
		deadline := now.Add(*r.messages.settings.session.WriteTimeout)
		e.signalMessagesLocked()
		r.mu.Unlock()
		e.mu.Unlock()
		err := e.internalIOWork("writer.frame", func() error {
			if err := socket.SetWriteDeadline(deadline); err != nil {
				return err
			}
			if err := writeBind(socket, frame.bytes); err != nil {
				return err
			}
			return socket.SetWriteDeadline(time.Time{})
		})
		if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
			err = fmt.Errorf("%w: %v", ErrWriteTimeout, err)
		}
		e.mu.Lock()
		r.mu.Lock()
		if err == nil && frame.kind == 2 {
			m.used.BusySent++
			r.messages.used.BusySent++
		}
		e.releaseOutputLocked(frame, true)
		e.internalActive--
		e.releaseInternalSourceLocked()
		m.lastActivity = time.Now()
		e.signalMessagesLocked()
		if err != nil {
			r.mu.Unlock()
			e.mu.Unlock()
			e.finish(err)
			return
		}
		if frame.closeAfter {
			r.mu.Unlock()
			e.mu.Unlock()
			e.finish(ErrClosed)
			return
		}
	}
}
