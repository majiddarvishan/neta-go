package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func (s *Session) readerLoop() {
	defer s.wg.Done()
	for {
		inbound, err := s.readFrame()
		if err != nil {
			if !s.isClosing() {
				if errors.Is(err, ErrCapacity) {
					s.beginClose(newOperationError("application admission", ErrCapacity), true)
				} else {
					s.failRead(err)
				}
			}
			return
		}
		if err := s.handleInboundFrame(inbound); err != nil {
			inbound.releaseAll()
			s.beginClose(err, true)
			return
		}
	}
}

func (s *Session) readFrame() (result inboundFrame, readErr error) {
	var applicationCharge *applicationReadCharge
	var completionCharge *completionReadCharge
	defer func() {
		if readErr != nil {
			applicationCharge.releaseAll()
			completionCharge.release()
		}
	}()

	reader := s.reader
	var headerBytes [wire.HeaderSize]byte
	first, err := reader.ReadByte()
	if err != nil {
		return inboundFrame{}, err
	}
	headerBytes[0] = first
	firstByteAt := time.Now()

	s.mu.Lock()
	frameAssemblyApplies := s.state == SessionStateBound || s.state == SessionStateUnbinding ||
		(s.role == sessionRoleServer && s.state == SessionStateBinding &&
			(s.bindResponseWriting || s.bindResponseSent))
	s.mu.Unlock()
	// The Frame Assembly deadline stays anchored to the first byte, including
	// the small Binding->Bound race after the server's Bind Response reaches
	// the peer. It is armed only when the rest of the Frame is not already
	// buffered, so complete buffered Frames cost no deadline syscalls.
	deadlineArmed := false
	armDeadline := func(needed int) error {
		if !frameAssemblyApplies || deadlineArmed || reader.Buffered() >= needed {
			return nil
		}
		deadlineArmed = true
		return s.conn.SetReadDeadline(firstByteAt.Add(s.config.frameAssemblyTimeout))
	}

	if err := armDeadline(wire.HeaderSize - 1); err != nil {
		return inboundFrame{}, err
	}
	// Peek+Discard reads the rest of the Header without passing a stack
	// array through an interface (which would heap-allocate it per Frame).
	rest, err := reader.Peek(wire.HeaderSize - 1)
	if err != nil {
		return inboundFrame{}, err
	}
	copy(headerBytes[1:], rest)
	if _, err := reader.Discard(wire.HeaderSize - 1); err != nil {
		return inboundFrame{}, err
	}
	header, err := wire.ParseHeader(headerBytes[:])
	if err != nil {
		return inboundFrame{}, err
	}

	switch header.Command {
	case wire.CommandUnbindRequest, wire.CommandUnbindResponse, wire.CommandEnquireLinkRequest, wire.CommandEnquireLinkResponse:
		if header.Length != wire.HeaderSize {
			return inboundFrame{}, fmt.Errorf("%w: control command must not carry a Body", ErrProtocol)
		}
	}

	bodyLength := int(header.Length) - wire.HeaderSize
	if header.Status == wire.CommandStatus(StatusBusy) && (header.Command != wire.CommandStreamResponse || bodyLength != 0) {
		return inboundFrame{}, ErrProtocol
	}
	// No Bind representation has more than one BindType byte plus 20 bytes
	// (V1 includes a terminator; V2 does not). Reject oversized Headers before
	// reading or allocating an unauthenticated Body.
	if (header.Command == wire.CommandBindRequest || header.Command == wire.CommandBindResponse) && bodyLength > 1+wire.MaxSystemIDLengthV2 {
		return inboundFrame{}, fmt.Errorf("%w: Bind body exceeds maximum length", ErrProtocol)
	}
	ignoreRequest := false
	rejectRequest := false
	ignoreResponse := false
	completionCapacityErr := false

	s.mu.Lock()
	state := s.state
	role := s.role
	bindType := s.bindType
	boundAdmissionReady := state == SessionStateBound ||
		(role == sessionRoleServer && state == SessionStateBinding &&
			(s.bindResponseWriting || s.bindResponseSent))
	if header.Command == wire.CommandStreamRequest {
		if boundAdmissionReady && role == sessionRoleClient && bindType == wire.BindUniDirectional {
			// neta-cpp uni-directional Client semantics are requester-only:
			// peer Requests are drained and ignored, not dispatched or fatal.
			ignoreRequest = true
		} else if boundAdmissionReady && s.handlers.onRequest != nil {
			//NOTE: Only the per-Session frame count can refuse a Request without closing the connection.
			if s.queuedIncomingFrames >= s.config.maxIncomingApplicationFrames {
				//NOTE: Count valid Request headers at the admission decision, even if no busy reply can be sent.
				if header.Sequence != 0 {
					s.overload.InboundFrameLimitRefusals++
					s.resources.inboundFrameLimitRefusals.Add(1)
				}

				//NOTE: Preserve the default close unless the receiver opted in.
				if !s.config.rejectOverloadedRequests {
					s.mu.Unlock()
					return inboundFrame{}, ErrCapacity
				}
				rejectRequest = true
			} else {
				//NOTE: Reserve bytes before reading the body of a Request that fits in the queue.
				applicationCharge, err = s.reserveIncomingApplicationLocked(uint64(header.Length))
				if err != nil {
					s.mu.Unlock()
					return inboundFrame{}, ErrCapacity
				}
			}
		} else {
			// No Application consumer or no longer accepting Application work.
			// Drain without allocating a user-retainable Body.
			ignoreRequest = true
		}
	} else if header.Command == wire.CommandStreamResponse {
		if !boundAdmissionReady && state != SessionStateUnbinding {
			s.mu.Unlock()
			return inboundFrame{}, ErrProtocol
		}
		pending := s.pending[header.Sequence]
		if pending == nil || pending.settled || !pending.writerClaimed {
			ignoreResponse = true
		} else {
			completionCharge = s.reserveCompletionLocked(pending, uint64(header.Length))
			completionCapacityErr = completionCharge == nil
		}
	}
	s.mu.Unlock()

	if err := armDeadline(bodyLength); err != nil {
		return inboundFrame{}, err
	}
	var body []byte
	//NOTE: Drain a refused Request under the same deadline without keeping its body.
	if ignoreRequest || rejectRequest || ignoreResponse || completionCapacityErr {
		if bodyLength < 0 {
			return inboundFrame{}, ErrProtocol
		}
		if _, err := reader.Discard(bodyLength); err != nil {
			return inboundFrame{}, err
		}
	} else if bodyLength > 0 {
		body = make([]byte, bodyLength)
		if _, err := io.ReadFull(reader, body); err != nil {
			return inboundFrame{}, err
		}
	}
	if deadlineArmed {
		if err := s.conn.SetReadDeadline(time.Time{}); err != nil {
			return inboundFrame{}, err
		}
	}
	switch header.Command {
	case wire.CommandUnbindRequest, wire.CommandUnbindResponse, wire.CommandEnquireLinkRequest, wire.CommandEnquireLinkResponse:
		if len(body) != 0 {
			return inboundFrame{}, fmt.Errorf("%w: control command has a non-empty Body", ErrProtocol)
		}
	}
	return inboundFrame{
		frame:                 wire.Frame{Header: header, Body: body},
		applicationCharge:     applicationCharge,
		completionCharge:      completionCharge,
		ignoreRequest:         ignoreRequest,
		rejectRequest:         rejectRequest,
		ignoreResponse:        ignoreResponse,
		completionCapacityErr: completionCapacityErr,
	}, nil
}

func (s *Session) noteActivityLocked() {
	s.lastActivity = time.Now()
	if s.state == SessionStateBound && s.enquireLinkQueued && !s.enquireLinkWriting {
		s.removeQueuedControlSequenceLocked(s.enquireLinkSequence)
		s.clearProbeLocked()
	}
}

func (s *Session) handleFrame(frame wire.Frame) error {
	return s.handleInboundFrame(inboundFrame{frame: frame})
}

func (s *Session) handleInboundFrame(inbound inboundFrame) error {
	frame := inbound.frame
	if frame.Header.Sequence == 0 {
		inbound.releaseAll()
		return ErrProtocol
	}
	s.mu.Lock()
	state := s.state
	role := s.role
	s.noteActivityLocked()
	s.mu.Unlock()
	// Correctness would allow skipping this wake for Bound traffic (the idle
	// probe is re-evaluated when the timer fires), but measurements show the
	// wake keeps a runtime P spinning and lowers single-request round-trip
	// latency on multi-core hosts; with O(1) deadline lookup it is cheap.
	s.signalControl()

	switch state {
	case SessionStateNew:
		if role != sessionRoleServer || frame.Header.Command != wire.CommandBindRequest {
			inbound.releaseAll()
			return ErrProtocol
		}
		return s.handlePreBindRequest(frame)
	case SessionStateBinding:
		if role == sessionRoleClient && frame.Header.Command == wire.CommandBindResponse {
			return s.handleClientBindResponse(frame)
		}
		if role == sessionRoleServer {
			s.mu.Lock()
			responseStarted := s.bindResponseWriting || s.bindResponseSent
			s.mu.Unlock()
			if !responseStarted {
				inbound.releaseAll()
				return ErrProtocol
			}
			select {
			case <-s.bound:
				return s.handleBoundInboundFrame(inbound, role)
			case <-s.closing:
				inbound.releaseAll()
				return ErrClosed
			}
		}
		inbound.releaseAll()
		return ErrProtocol
	case SessionStateBound, SessionStateUnbinding:
		return s.handleBoundInboundFrame(inbound, role)
	default:
		inbound.releaseAll()
		return ErrClosed
	}
}

func (s *Session) handlePreBindRequest(frame wire.Frame) error {
	if frame.Header.Sequence == 0 {
		return ErrProtocol
	}
	// The first Bind is the version discriminator. V1 carries a trailing
	// NUL; V2 does not. This does not add a Frame Header or probe command.
	version := ProtocolVersionV2
	if len(frame.Body) > 0 && frame.Body[len(frame.Body)-1] == 0 {
		version = ProtocolVersionV1
	}
	// A V1-only Server must never accept a V2 Bind.
	if version > s.config.protocolVersion {
		return fmt.Errorf("%w: unsupported Bind protocol version %d", ErrProtocol, version)
	}
	decodeBind := wire.DecodeBindRequest
	if version == ProtocolVersionV2 {
		decodeBind = wire.DecodeBindRequestV2
	}
	bind, err := decodeBind(frame)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrProtocol, err)
	}
	event := bindRequestEvent{
		info: BindInfo{
			SystemID: bind.SystemID, BindType: uint8(bind.Type), RemoteAddr: s.remoteAddr,
		},
		sequence: frame.Header.Sequence,
		decision: make(chan bindDecision, 1),
	}

	s.mu.Lock()
	if s.state != SessionStateNew || s.pendingBind != nil {
		s.mu.Unlock()
		return ErrClosing
	}
	// Version is selected once before exposing the Bind to the owner.
	s.protocolVersion = version
	s.pendingBind = &event
	s.mu.Unlock()

	select {
	case s.bindRequests <- event:
	case <-s.closing:
		return ErrClosed
	}

	var decision bindDecision
	select {
	case decision = <-event.decision:
	case <-s.closing:
		return ErrClosed
	}

	status := wire.StatusOK
	cause := error(nil)
	if decision.err != nil {
		status = wire.StatusFailed
		cause = fmt.Errorf("%w: %v", ErrBindRejected, decision.err)
	}

	encodeResponse := wire.EncodeBindResponse
	if version == ProtocolVersionV2 {
		encodeResponse = wire.EncodeBindResponseV2
	}
	response, err := encodeResponse(frame.Header.Sequence, status, wire.Bind{
		Type: bind.Type, SystemID: decision.serverSystemID,
	})
	if err != nil {
		return fmt.Errorf("%w: %v", ErrProtocol, err)
	}

	s.mu.Lock()
	if s.state != SessionStateNew {
		s.mu.Unlock()
		return ErrClosing
	}
	s.setStateLocked(SessionStateBinding)
	s.bindSequence = frame.Header.Sequence
	s.bindType = bind.Type
	s.systemID = bind.SystemID
	err = s.enqueueControlLocked(&outboundFrame{
		bytes:        response,
		control:      true,
		bindResponse: true,
		afterWrite: func() {
			if cause != nil {
				s.beginClose(cause, true)
				return
			}
			s.markBound(bind.SystemID, bind.Type)
		},
	})
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return nil
}

func (s *Session) handleClientBindResponse(frame wire.Frame) error {
	s.mu.Lock()
	sequence := s.bindSequence
	requestStarted := s.bindRequestWriting || s.bindRequestSent
	s.mu.Unlock()
	if frame.Header.Sequence != sequence || !requestStarted {
		return ErrProtocol
	}
	if frame.Header.Status != wire.StatusOK {
		s.beginClose(ErrBindRejected, true)
		return nil
	}
	s.mu.Lock()
	version := s.protocolVersion
	s.mu.Unlock()
	decodeResponse := wire.DecodeBindResponse
	if version == ProtocolVersionV2 {
		decodeResponse = wire.DecodeBindResponseV2
	}
	bind, err := decodeResponse(frame)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrProtocol, err)
	}
	s.mu.Lock()
	requestedBindType := s.bindType
	s.mu.Unlock()
	if bind.Type != requestedBindType {
		return fmt.Errorf("%w: Bind Response type does not match the Client request", ErrProtocol)
	}
	s.markBound(bind.SystemID, bind.Type)
	return nil
}

func (s *Session) handleBoundFrame(frame wire.Frame, role sessionRole) error {
	return s.handleBoundInboundFrame(inboundFrame{frame: frame}, role)
}

func (s *Session) handleBoundInboundFrame(inbound inboundFrame, role sessionRole) error {
	frame := inbound.frame
	switch frame.Header.Command {
	case wire.CommandStreamRequest:
		if inbound.ignoreRequest {
			return nil
		}

		//NOTE: The reader drained this Request. Reply on this Session without dispatching a callback.
		if inbound.rejectRequest {
			return s.enqueueBusyResponse(frame.Header.Sequence)
		}

		s.dispatchMu.Lock()
		s.mu.Lock()
		currentState := s.state
		currentBindType := s.bindType
		s.mu.Unlock()
		if currentState != SessionStateBound {
			s.dispatchMu.Unlock()
			inbound.applicationCharge.releaseAll()
			return nil
		}
		if role == sessionRoleClient && currentBindType == wire.BindUniDirectional {
			s.dispatchMu.Unlock()
			inbound.applicationCharge.releaseAll()
			return ErrProtocol
		}
		if s.handlers.onRequest == nil {
			s.dispatchMu.Unlock()
			inbound.applicationCharge.releaseAll()
			return nil
		}
		task := callbackTask{
			session:           s,
			name:              "OnRequest",
			kind:              callbackTaskRequest,
			request:           Request{Sequence: frame.Header.Sequence, Payload: frame.Body},
			applicationCharge: inbound.applicationCharge,
		}
		// State was Bound under this dispatchMu hold, so Forced Close has
		// not begun: skip the redundant re-check (REV-P09).
		accepted := s.enqueueCallbackCheckedWithDispatchLock(callbackApplication, task)
		s.dispatchMu.Unlock()
		if !accepted {
			s.beginClose(ErrCapacity, true)
		}
		return nil

	case wire.CommandStreamResponse:
		if inbound.ignoreResponse {
			return nil
		}
		response := Response{
			Sequence: frame.Header.Sequence,
			Status:   uint8(frame.Header.Status),
			Payload:  frame.Body,
		}
		if inbound.completionCapacityErr {
			s.completeRequestWithCharge(frame.Header.Sequence, response, ErrCapacity, nil)
		} else {
			s.completeRequestWithCharge(frame.Header.Sequence, response, nil, inbound.completionCharge)
		}
		return nil

	case wire.CommandEnquireLinkRequest:
		response, err := wire.EncodeEnquireLinkResponse(frame.Header.Sequence)
		if err != nil {
			return err
		}
		s.mu.Lock()
		if s.isClosingLocked() {
			s.mu.Unlock()
			return ErrClosed
		}
		err = s.enqueueControlLocked(&outboundFrame{bytes: response, control: true})
		s.mu.Unlock()
		if err != nil {
			s.beginClose(err, true)
		}
		return nil

	case wire.CommandEnquireLinkResponse:
		s.mu.Lock()
		if frame.Header.Sequence == s.enquireLinkSequence {
			if s.enquireLinkWriting {
				s.enquireLinkResponseSeen = true
			} else if s.enquireLinkOutstanding {
				s.enquireLinkOutstanding = false
				s.enquireLinkDeadline = time.Time{}
			}
		}
		s.mu.Unlock()
		s.signalControl()
		return nil

	case wire.CommandUnbindRequest:
		response, err := wire.EncodeUnbindResponse(frame.Header.Sequence)
		if err != nil {
			return err
		}
		s.dispatchMu.Lock()
		s.mu.Lock()
		if s.isClosingLocked() {
			s.mu.Unlock()
			s.dispatchMu.Unlock()
			return ErrClosed
		}
		if s.state == SessionStateBound {
			s.setStateLocked(SessionStateUnbinding)
			s.unbindDeadline = time.Now().Add(s.config.unbindTimeout)
			if s.enquireLinkQueued && !s.enquireLinkWriting {
				s.removeQueuedControlSequenceLocked(s.enquireLinkSequence)
			}
			s.clearProbeLocked()
		}
		err = s.enqueueControlLocked(&outboundFrame{
			bytes:      response,
			control:    true,
			barrier:    true,
			afterWrite: func() { s.beginClose(nil, false) },
		})
		s.mu.Unlock()
		s.dispatchMu.Unlock()
		if err != nil {
			s.beginClose(err, true)
		}
		s.signalControl()
		return nil

	case wire.CommandUnbindResponse:
		s.mu.Lock()
		matches := s.state == SessionStateUnbinding && frame.Header.Sequence == s.unbindSequence && (s.unbindRequestWriting || s.unbindRequestSent)
		s.mu.Unlock()
		if matches {
			s.beginClose(nil, false)
		}
		return nil

	default:
		return ErrProtocol
	}
}

// Writer batching bounds (REV-P01). A batch is written with one vectored
// write and one write deadline. It never exceeds maxWriteBatchFrames frames,
// nor maxWriteBatchBytes unless its first frame alone is larger, so the
// WriteTimeout applies to at most max(one Frame, 64 KiB) of data.
const (
	maxWriteBatchFrames = 64 // each frame uses at most two iovecs
	maxWriteBatchBytes  = 64 << 10
)

// dropFrontFrames removes the first n frames in place, keeping the slice's
// backing array so a drained queue does not reallocate on the next append.
func dropFrontFrames(queue []*outboundFrame, n int) []*outboundFrame {
	if n == 0 {
		return queue
	}
	remaining := copy(queue, queue[n:])
	clear(queue[remaining:])
	return queue[:remaining]
}

// endsWriteBatch reports whether item must be the last frame of its batch:
// frames with post-write actions or handshake/barrier semantics are written
// alone at the end of a batch so later frames observe their completed effect.
func (item *outboundFrame) endsWriteBatch() bool {
	return item.afterWrite != nil || item.barrier || item.bindRequest || item.bindResponse || item.unbindRequest
}

func (s *Session) claimOutboundLocked(item *outboundFrame) {
	if item.bindRequest {
		s.bindRequestWriting = true
	}
	if item.bindResponse {
		s.bindResponseWriting = true
	}
	if item.unbindRequest {
		s.unbindRequestWriting = true
	}
	if item.controlSeq != 0 && item.controlSeq == s.enquireLinkSequence && s.enquireLinkQueued {
		s.enquireLinkWriting = true
	}
	if item.requestSeq != 0 {
		if pending := s.pending[item.requestSeq]; pending != nil {
			pending.writerClaimed = true
		}
	}
}

func (s *Session) completeOutboundLocked(item *outboundFrame) {
	if item.bindRequest {
		s.bindRequestWriting = false
		s.bindRequestSent = true
	}
	if item.bindResponse {
		s.bindResponseWriting = false
		s.bindResponseSent = true
	}
	if item.unbindRequest {
		s.unbindRequestWriting = false
		s.unbindRequestSent = true
	}
}

func (s *Session) writerLoop() {
	defer s.wg.Done()
	var batch []*outboundFrame
	var buffers net.Buffers
	// pending is reused so passing its address to WriteTo allocates once.
	pending := new(net.Buffers)
	for {
		s.mu.Lock()
		for len(s.controlQueue) == 0 && len(s.appQueue) == 0 && len(s.barrierQueue) == 0 && !s.isClosingLocked() {
			s.cond.Wait()
		}
		if s.isClosingLocked() {
			s.mu.Unlock()
			return
		}

		batch = batch[:0]
		buffers = buffers[:0]
		batchBytes := 0
		wakeControl := false
		// Priority order: control, then Application FIFO, then the Unbind
		// barrier, which can never pass a previously admitted Application
		// frame. Queues are read by index and compacted once per batch.
		controlTaken, appTaken, barrierTaken := 0, 0, 0
		for len(batch) < maxWriteBatchFrames {
			var item *outboundFrame
			var taken *int
			switch {
			case controlTaken < len(s.controlQueue):
				item, taken = s.controlQueue[controlTaken], &controlTaken
			case appTaken < len(s.appQueue):
				item, taken = s.appQueue[appTaken], &appTaken
			case barrierTaken < len(s.barrierQueue):
				item, taken = s.barrierQueue[barrierTaken], &barrierTaken
			}
			if item == nil {
				break
			}
			if len(batch) > 0 && batchBytes+item.size() > maxWriteBatchBytes {
				break
			}
			*taken++
			s.claimOutboundLocked(item)
			batch = append(batch, item)
			buffers = append(buffers, item.bytes)
			if len(item.payload) > 0 {
				buffers = append(buffers, item.payload)
			}
			batchBytes += item.size()
			if item.control {
				wakeControl = true
			}
			if item.endsWriteBatch() {
				wakeControl = true
				break
			}
		}
		s.controlQueue = dropFrontFrames(s.controlQueue, controlTaken)
		s.appQueue = dropFrontFrames(s.appQueue, appTaken)
		s.barrierQueue = dropFrontFrames(s.barrierQueue, barrierTaken)
		s.activeWrite = batch[len(batch)-1]
		writeStartedAt := time.Now()
		s.mu.Unlock()

		// WriteTo consumes its receiver; keep buffers for reuse.
		*pending = buffers
		err := writeBuffersUntil(s.conn, pending, writeStartedAt.Add(s.config.writeTimeout))

		s.mu.Lock()
		for _, item := range batch {
			if item.busyResponse {
				item.busyWritten = err == nil
			}
			s.releaseFrameChargeLocked(item)
		}
		s.activeWrite = nil
		if err == nil && !s.isClosingLocked() {
			// A successfully written frame resets inactivity just like an
			// inbound frame. Cancel a probe that was queued behind this Write.
			s.noteActivityLocked()
			for _, item := range batch {
				s.completeOutboundLocked(item)
			}
		}
		s.mu.Unlock()
		// Application-only batches change no control deadline (REV-P03).
		if wakeControl || err != nil {
			s.signalControl()
		}

		if err != nil {
			if errors.Is(err, ErrWriteTimeout) {
				s.beginClose(newOperationError("write", ErrWriteTimeout), true)
			} else {
				s.beginClose(newOperationError("write", err), true)
			}
			return
		}
		for i, item := range batch {
			if item.afterWrite != nil {
				item.afterWrite()
			}
			batch[i] = nil
		}
		clear(buffers)
	}
}

// writeBuffersUntil writes every buffer with a single deadline. On a TCP
// connection net.Buffers uses one vectored write (writev) for the batch.
func writeBuffersUntil(conn net.Conn, buffers *net.Buffers, deadline time.Time) error {
	if !time.Now().Before(deadline) {
		return ErrWriteTimeout
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	if _, err := buffers.WriteTo(conn); err != nil {
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return fmt.Errorf("%w: %v", ErrWriteTimeout, err)
		}
		return err
	}
	return nil
}

func writeFullFrame(conn net.Conn, frame []byte, timeout time.Duration) error {
	if timeout <= 0 {
		return ErrWriteTimeout
	}
	return writeFullFrameUntil(conn, frame, time.Now().Add(timeout))
}

func writeFullFrameUntil(conn net.Conn, frame []byte, deadline time.Time) error {
	if !time.Now().Before(deadline) {
		return ErrWriteTimeout
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	defer conn.SetWriteDeadline(time.Time{})

	for written := 0; written < len(frame); {
		n, err := conn.Write(frame[written:])
		if n > 0 {
			written += n
		}
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				return fmt.Errorf("%w: %v", ErrWriteTimeout, err)
			}
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

func (s *Session) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.isClosingLocked()
}

func (s *Session) waitForClose(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-s.done:
		return s.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}
