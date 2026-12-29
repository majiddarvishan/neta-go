package gofirst

import (
	"fmt"
	"io"
	"net"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func discardMessage(socket net.Conn, n int64) error {
	var scratch [4096]byte
	for n > 0 {
		count := n
		if count > int64(len(scratch)) {
			count = int64(len(scratch))
		}
		if _, err := io.ReadFull(socket, scratch[:count]); err != nil {
			return err
		}
		n -= count
	}
	return nil
}

func (e *bindEntry) readMessages(socket net.Conn) error {
	reader := newMessageReadConn(socket)
	socket = reader
	settings := e.owner.messages.settings.session
	for {
		var header wire.Header
		err := e.internalIO("reader.header", func() error {
			var bytes [wire.HeaderSize]byte
			if _, err := io.ReadFull(socket, bytes[:1]); err != nil {
				return err
			}
			if err := socket.SetReadDeadline(reader.frameStarted().Add(*settings.FrameAssemblyTimeout)); err != nil {
				return err
			}
			if _, err := io.ReadFull(socket, bytes[1:]); err != nil {
				return err
			}
			var parseErr error
			header, parseErr = wire.ParseHeader(bytes[:])
			if parseErr != nil {
				return fmt.Errorf("%w: %v", ErrProtocol, parseErr)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if header.Sequence == 0 {
			return ErrProtocol
		}
		if header.Status == 0xfe && (header.Command != wire.CommandStreamResponse || header.Length != wire.HeaderSize) {
			return ErrProtocol
		}
		e.mu.Lock()
		e.owner.mu.Lock()
		e.messages.lastActivity = time.Now()
		e.signalMessagesLocked()
		e.owner.mu.Unlock()
		e.mu.Unlock()
		switch header.Command {
		case wire.CommandStreamRequest:
			if header.Status != wire.StatusOK {
				return ErrProtocol
			}
			if err := e.readRequest(socket, header); err != nil {
				return err
			}
		case wire.CommandStreamResponse:
			if err := e.readResponse(socket, header); err != nil {
				return err
			}
		default:
			if header.Length != wire.HeaderSize || header.Status != wire.StatusOK {
				return ErrProtocol
			}
			if err := e.readControl(header); err != nil {
				return err
			}
		}
		if err := e.internalIO("reader.deadline", func() error { return socket.SetReadDeadline(time.Time{}) }); err != nil {
			return err
		}
	}
}

func (e *bindEntry) readControl(header wire.Header) error {
	e.mu.Lock()
	r := e.owner
	r.mu.Lock()
	defer e.mu.Unlock()
	defer r.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	m := e.messages
	switch header.Command {
	case wire.CommandEnquireLinkRequest:
		return e.controlLocked(wire.CommandEnquireLinkResponse, header.Sequence, false, false)
	case wire.CommandEnquireLinkResponse:
		if m.probeSequence == header.Sequence {
			m.probeSequence = 0
			m.probeDeadline = time.Time{}
		}
	case wire.CommandUnbindRequest:
		m.draining = true
		return e.controlLocked(wire.CommandUnbindResponse, header.Sequence, false, true)
	case wire.CommandUnbindResponse:
		if m.unbindSent && m.unbindSequence == header.Sequence {
			return ErrClosed
		}
	default:
		return ErrProtocol
	}
	e.signalMessagesLocked()
	return nil
}

func (e *bindEntry) reserveIncomingLocked(n int64) error {
	m, o := e.messages, e.owner.messages
	s, l := o.settings.session, o.settings.owner
	var counter *uint64
	var total *uint64
	switch {
	case m.used.InboundQueueFrames >= s.InboundQueueFrames:
		counter, total = &m.used.SessionQueueFull, &o.used.SessionQueueFull
	case o.used.InboundQueueFrames >= l.InboundQueueFrames:
		counter, total = &m.used.OwnerQueueFull, &o.used.OwnerQueueFull
	case m.used.InboundQueueBytes+n > s.InboundQueueBytes:
		counter, total = &m.used.SessionQueueBytesFull, &o.used.SessionQueueBytesFull
	case o.used.InboundQueueBytes+n > l.InboundQueueBytes:
		counter, total = &m.used.OwnerQueueBytesFull, &o.used.OwnerQueueBytesFull
	}
	if counter != nil {
		*counter++
		*total++
		return ErrCapacity
	}
	if m.used.ApplicationBytes+n > s.ApplicationBytes || o.used.ApplicationBytes+n > l.ApplicationBytes {
		return ErrCapacity
	}
	m.used.InboundQueueFrames++
	o.used.InboundQueueFrames++
	m.used.InboundQueueBytes += n
	o.used.InboundQueueBytes += n
	m.used.ApplicationBytes += n
	o.used.ApplicationBytes += n
	return nil
}

func (e *bindEntry) readRequest(socket net.Conn, header wire.Header) error {
	e.mu.Lock()
	r := e.owner
	r.mu.Lock()
	if e.closed {
		r.mu.Unlock()
		e.mu.Unlock()
		return ErrClosed
	}
	if !r.messages.server && e.info.Peer.BindType == wire.BindUniDirectional {
		r.mu.Unlock()
		e.mu.Unlock()
		return e.discardInternal(socket, int64(header.Length)-wire.HeaderSize)
	}
	if r.stopping || e.messages.draining {
		r.mu.Unlock()
		e.mu.Unlock()
		return e.discardInternal(socket, int64(header.Length)-wire.HeaderSize)
	}
	err := e.reserveIncomingLocked(int64(header.Length))
	if err == nil {
		e.messages.opportunities++
	}
	busy := e.busyAgreed
	r.mu.Unlock()
	e.mu.Unlock()
	if err != nil {
		if !busy {
			return err
		}
		if err := e.discardInternal(socket, int64(header.Length)-wire.HeaderSize); err != nil {
			return err
		}
		e.mu.Lock()
		r.mu.Lock()
		if !e.closed {
			err = e.controlLocked(wire.CommandStreamResponse, header.Sequence, true, false)
		}
		r.mu.Unlock()
		e.mu.Unlock()
		return err
	}
	payload := make([]byte, int(header.Length)-wire.HeaderSize)
	readErr := e.internalIO("reader.request-body", func() error {
		_, err := io.ReadFull(socket, payload)
		return err
	})
	e.mu.Lock()
	r.mu.Lock()
	defer e.mu.Unlock()
	defer r.mu.Unlock()
	if readErr != nil || e.closed {
		if !e.closed {
			e.messages.opportunities--
		}
		e.releaseIncomingLocked(int64(header.Length), true)
		if readErr != nil {
			return readErr
		}
		return ErrClosed
	}
	token := ResponseToken{conn: connection{e.handle}, owner: r.messages.identity, sequence: header.Sequence, credit: &replyCredit{}}
	e.messages.inbound = append(e.messages.inbound, &incomingWork{payload: payload, sequence: header.Sequence, token: token})
	e.readyApplicationLocked()
	e.signalMessagesLocked()
	return nil
}

func (e *bindEntry) releaseIncomingLocked(n int64, queued bool) {
	m, o := e.messages, e.owner.messages
	if queued {
		m.used.InboundQueueFrames--
		o.used.InboundQueueFrames--
		m.used.InboundQueueBytes -= n
		o.used.InboundQueueBytes -= n
	}
	m.used.ApplicationBytes -= n
	o.used.ApplicationBytes -= n
	e.signalMessagesLocked()
}

func (e *bindEntry) readResponse(socket net.Conn, header wire.Header) error {
	e.mu.Lock()
	r := e.owner
	r.mu.Lock()
	m, o := e.messages, r.messages
	p := m.pending[header.Sequence]
	if p == nil {
		m.used.LateResponses++
		o.used.LateResponses++
		r.mu.Unlock()
		e.mu.Unlock()
		return e.discardInternal(socket, int64(header.Length)-wire.HeaderSize)
	}
	p.reading = true
	oversize := int(header.Length)-wire.HeaderSize > p.max
	if !oversize {
		extra := p.credit - int64(header.Length)
		p.credit -= extra
		m.used.ResponseBytes -= extra
		o.used.ResponseBytes -= extra
	}
	r.mu.Unlock()
	e.mu.Unlock()
	var payload []byte
	var err error
	if oversize {
		err = e.discardInternal(socket, int64(header.Length)-wire.HeaderSize)
	} else {
		payload = make([]byte, int(header.Length)-wire.HeaderSize)
		err = e.internalIO("reader.response-body", func() error {
			_, readErr := io.ReadFull(socket, payload)
			return readErr
		})
	}
	e.mu.Lock()
	r.mu.Lock()
	p.reading = false
	if !p.completed {
		switch {
		case err != nil:
			e.completeLocked(p, Response{}, err)
		case oversize:
			m.used.ResponseTooLarge++
			o.used.ResponseTooLarge++
			e.completeLocked(p, Response{}, ErrResponseTooLarge)
		default:
			e.completeLocked(p, Response{e.id, header.Sequence, Status(header.Status), payload}, nil)
		}
	}
	e.releaseResponseLocked(p)
	e.signalMessagesLocked()
	r.mu.Unlock()
	e.mu.Unlock()
	return err
}
