package core

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// ProtocolVersion returns the Session's selected wire version.
// Clients select the configured version; Servers identify it from the first
// Bind Request. The version never changes once the Session is Bound.
func (s *Session) ProtocolVersion() ProtocolVersion {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.protocolVersion
}

// SendRequest snapshots payload, admits one Stream Request without waiting for
// network I/O, and reports its terminal result through completion.
func (s *Session) SendRequest(payload []byte, completion CompletionHandler) (uint32, error) {
	return s.sendRequest(payload, completion, false)
}

// SendRequestOwned is SendRequest without the payload snapshot: on success
// the Session takes ownership of payload and writes it directly to the
// connection, avoiding one full copy for large payloads. The caller must not
// modify or reuse payload after a successful return; the Session releases it
// after the frame is written or discarded. On error the caller keeps
// ownership. Use SendRequest when the buffer will be reused.
func (s *Session) SendRequestOwned(payload []byte, completion CompletionHandler) (uint32, error) {
	return s.sendRequest(payload, completion, true)
}

// Request sends payload and waits for its matching Response. It is a
// synchronous convenience over SendRequest: payload is snapshotted, and a
// peer status other than StatusOK is reported in Response.Status with a nil
// error. Transport, timeout and capacity failures are returned as errors.
//
// If ctx ends first, Request returns ctx.Err() immediately; the underlying
// Request still settles exactly once within the Session's RequestTimeout,
// and its Response is discarded.
func (s *Session) Request(ctx context.Context, payload []byte) (Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	result := make(chan requestResult, 1)
	if _, err := s.SendRequest(payload, func(response Response, err error) {
		result <- requestResult{response: response, err: err}
	}); err != nil {
		return Response{}, err
	}
	select {
	case r := <-result:
		return r.response, r.err
	case <-ctx.Done():
		return Response{}, ctx.Err()
	}
}

type requestResult struct {
	response Response
	err      error
}

// SendNoWait admits a one-way Stream Request without creating pending response
// state or a Completion callback.
func (s *Session) SendNoWait(payload []byte) (uint32, error) {
	return s.sendNoWait(payload, false)
}

// SendNoWaitOwned is SendNoWait with the ownership-transfer contract of
// SendRequestOwned: the caller must not modify or reuse payload after a
// successful return.
func (s *Session) SendNoWaitOwned(payload []byte) (uint32, error) {
	return s.sendNoWait(payload, true)
}

// newOutboundStream prepares a Stream frame descriptor in item. Snapshot
// sends copy payload into one contiguous frame; owned sends keep payload by
// reference and encode only the Header.
func newOutboundStream(item *outboundFrame, command wire.CommandID, status wire.CommandStatus, sequence uint32, payload []byte, owned bool) error {
	if !owned {
		frame, err := buildStreamFrame(command, status, sequence, payload)
		if err != nil {
			return err
		}
		item.bytes = frame
		return nil
	}
	header, err := marshalStreamHeader(command, status, sequence, len(payload))
	if err != nil {
		return err
	}
	item.header = header
	item.bytes = item.header[:]
	item.payload = payload
	return nil
}

func (s *Session) sendRequest(payload []byte, completion CompletionHandler, owned bool) (uint32, error) {
	if completion == nil {
		return 0, fmt.Errorf("%w: SendRequest requires a CompletionHandler", ErrNilHandler)
	}
	frameBytes, err := streamFrameSize(payload)
	if err != nil {
		return 0, err
	}

	s.mu.Lock()
	if err := s.applicationSendErrorLocked(); err != nil {
		s.mu.Unlock()
		return 0, err
	}
	if s.role == sessionRoleServer && s.bindType == wire.BindUniDirectional {
		s.mu.Unlock()
		return 0, ErrProtocol
	}
	if err := s.reserveOutgoingRequestLocked(frameBytes); err != nil {
		s.mu.Unlock()
		return 0, err
	}
	s.admissionCount++
	s.mu.Unlock()

	// Resource reservations precede allocation/copy. The in-flight admission
	// count keeps Done behind this operation if Close races the snapshot.
	record := &requestRecord{
		pending: pendingRequest{completion: completion, requestCredit: true},
		frame:   outboundFrame{applicationCharged: true},
	}
	pending := &record.pending
	item := &record.frame
	err = newOutboundStream(item, wire.CommandStreamRequest, wire.StatusOK, 0, payload, owned)

	s.mu.Lock()
	if err == nil {
		err = s.applicationSendErrorLocked()
	}
	var sequence uint32
	if err == nil {
		if sequence = s.nextSequenceLocked(); sequence == 0 {
			err = ErrCapacity
		}
	}
	if err == nil {
		binary.BigEndian.PutUint32(item.bytes[6:10], sequence)
		item.requestSeq = sequence
		err = s.enqueueApplicationLocked(item)
	}
	if err != nil {
		s.releaseOutgoingApplicationReservationLocked(frameBytes)
		s.releaseRequestAdmissionLocked()
		s.finishAdmissionLocked()
		s.mu.Unlock()
		return 0, err
	}
	// RequestTimeout starts at successful FIFO admission, not before the
	// payload snapshot or while capacity is still being reserved.
	pending.deadline = time.Now().Add(s.config.requestTimeout)
	earliest := s.addPendingLocked(sequence, pending)
	s.finishAdmissionLocked()
	s.mu.Unlock()

	// The control timer already covers any earlier deadline; wake it only
	// when this Request became the earliest one (REV-P03).
	if earliest {
		s.signalControl()
	}
	return sequence, nil
}

func (s *Session) sendNoWait(payload []byte, owned bool) (uint32, error) {
	frameBytes, err := streamFrameSize(payload)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	if err := s.applicationSendErrorLocked(); err != nil {
		s.mu.Unlock()
		return 0, err
	}
	if s.role == sessionRoleServer && s.bindType == wire.BindUniDirectional {
		s.mu.Unlock()
		return 0, ErrProtocol
	}
	if err := s.reserveOutgoingApplicationLocked(frameBytes); err != nil {
		s.mu.Unlock()
		return 0, err
	}
	s.admissionCount++
	s.mu.Unlock()

	item := &outboundFrame{applicationCharged: true}
	err = newOutboundStream(item, wire.CommandStreamRequest, wire.StatusOK, 0, payload, owned)

	s.mu.Lock()
	if err == nil {
		err = s.applicationSendErrorLocked()
	}
	var sequence uint32
	if err == nil {
		if sequence = s.nextSequenceLocked(); sequence == 0 {
			err = ErrCapacity
		}
	}
	if err == nil {
		binary.BigEndian.PutUint32(item.bytes[6:10], sequence)
		err = s.enqueueApplicationLocked(item)
	}
	if err != nil {
		s.releaseOutgoingApplicationReservationLocked(frameBytes)
		s.finishAdmissionLocked()
		s.mu.Unlock()
		return 0, err
	}
	s.finishAdmissionLocked()
	s.mu.Unlock()
	return sequence, nil
}

// SendResponse admits a Stream Response using the original peer Request
// Sequence. Payload is snapshotted before the method returns successfully.
func (s *Session) SendResponse(sequence uint32, payload []byte, status uint8) error {
	if sequence == 0 || status == StatusBusy {
		return ErrProtocol
	}
	frameBytes, err := streamFrameSize(payload)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if err := s.applicationSendErrorLocked(); err != nil {
		s.mu.Unlock()
		return err
	}
	if s.role == sessionRoleClient && s.bindType == wire.BindUniDirectional {
		s.mu.Unlock()
		return ErrProtocol
	}
	if err := s.reserveOutgoingApplicationLocked(frameBytes); err != nil {
		s.mu.Unlock()
		return err
	}
	s.admissionCount++
	s.mu.Unlock()

	frame, err := buildStreamFrame(wire.CommandStreamResponse, wire.CommandStatus(status), sequence, payload)

	s.mu.Lock()
	if err != nil {
		s.releaseOutgoingApplicationReservationLocked(frameBytes)
		s.finishAdmissionLocked()
		s.mu.Unlock()
		return err
	}
	if err := s.applicationSendErrorLocked(); err != nil {
		s.releaseOutgoingApplicationReservationLocked(frameBytes)
		s.finishAdmissionLocked()
		s.mu.Unlock()
		return err
	}
	item := &outboundFrame{bytes: frame, applicationCharged: true}
	if err := s.enqueueApplicationLocked(item); err != nil {
		s.releaseOutgoingApplicationReservationLocked(frameBytes)
		s.finishAdmissionLocked()
		s.mu.Unlock()
		return err
	}
	s.finishAdmissionLocked()
	s.mu.Unlock()
	return nil
}

func (s *Session) applicationSendErrorLocked() error {
	switch s.state {
	case SessionStateBound:
		return nil
	case SessionStateNew, SessionStateBinding:
		return ErrNotBound
	case SessionStateUnbinding:
		return ErrClosing
	default:
		return ErrClosed
	}
}

// Unbind performs the approved graceful Unbind sequence. It closes new
// Application admission atomically, drains already-admitted Frames in FIFO
// order, and waits for the matching Unbind Response or a bounded close.
func (s *Session) Unbind(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.dispatchMu.Lock()
	s.mu.Lock()
	var admissionErr error
	switch s.state {
	case SessionStateBound:
		sequence := s.nextSequenceLocked()
		if sequence == 0 {
			admissionErr = ErrCapacity
			break
		}
		frame, err := wire.EncodeUnbindRequest(sequence)
		if err != nil {
			admissionErr = err
			break
		}
		s.setStateLocked(SessionStateUnbinding)
		if s.enquireLinkQueued && !s.enquireLinkWriting {
			s.removeQueuedControlSequenceLocked(s.enquireLinkSequence)
		}
		s.clearProbeLocked()
		s.unbindSequence = sequence
		s.unbindDeadline = time.Now().Add(s.config.unbindTimeout)
		admissionErr = s.enqueueControlLocked(&outboundFrame{bytes: frame, control: true, barrier: true, unbindRequest: true})
	case SessionStateUnbinding:
		// Join the existing graceful Unbind operation.
	case SessionStateClosing, SessionStateClosed:
		s.mu.Unlock()
		s.dispatchMu.Unlock()
		select {
		case <-s.done:
			return s.Err()
		default:
			return ErrClosing
		}
	default:
		s.mu.Unlock()
		s.dispatchMu.Unlock()
		return ErrNotBound
	}
	s.mu.Unlock()
	s.dispatchMu.Unlock()
	if admissionErr != nil {
		s.beginClose(admissionErr, true)
		return admissionErr
	}
	s.signalControl()

	select {
	case <-s.done:
		return s.Err()
	case <-ctx.Done():
		// The caller's earlier Context wins the wait, but the Session's
		// terminal lifecycle classification remains the approved Unbind timeout.
		s.beginClose(ErrUnbindTimeout, true)
		<-s.done
		return ctx.Err()
	}
}

// Close initiates Forced Close A and returns without waiting for internal
// teardown or arbitrary user callbacks.
func (s *Session) Close() {
	s.beginClose(ErrClosed, true)
}

// Done closes after transport loops, timers and internal Session state have
// been torn down and the terminal cause has become immutable.
func (s *Session) Done() <-chan struct{} { return s.done }

// Err returns the terminal cause. It is immutable after Done closes.
func (s *Session) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeCause
}

// State returns the Session's current lifecycle state.
func (s *Session) State() SessionState {
	return SessionState(s.stateSnapshot.Load())
}

// SystemID returns the peer identity accepted during Bind, or an empty string
// before that identity has been published.
func (s *Session) SystemID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.systemID
}

// RemoteAddr returns the peer's TCP address.
func (s *Session) RemoteAddr() net.Addr { return s.remoteAddr }

func (s *Session) completeRequest(sequence uint32, response Response, resultErr error) {
	s.completeRequestWithCharge(sequence, response, resultErr, nil)
}

func (s *Session) completeRequestWithCharge(sequence uint32, response Response, resultErr error, charge *completionReadCharge) {
	s.dispatchMu.Lock()
	s.mu.Lock()
	pending := s.pending[sequence]
	if pending == nil || pending.settled || !pending.writerClaimed {
		s.mu.Unlock()
		s.dispatchMu.Unlock()
		charge.release()
		return
	}
	if resultErr == nil && response.Status == StatusBusy {
		s.overload.BusyResponsesReceived++
		s.resources.busyResponsesReceived.Add(1)
	}
	s.settlePendingLocked(pending)
	task := s.completionTaskWithChargeLocked(sequence, pending, response, resultErr, charge)
	s.mu.Unlock()

	accepted := s.enqueueCallbackWithDispatchLock(callbackCompletion, task)
	s.dispatchMu.Unlock()
	if !accepted {
		s.beginClose(ErrCapacity, true)
	}
}

func (s *Session) completionTaskLocked(sequence uint32, pending *pendingRequest, response Response, resultErr error) callbackTask {
	return s.completionTaskWithChargeLocked(sequence, pending, response, resultErr, nil)
}

func (s *Session) completionTaskWithChargeLocked(sequence uint32, pending *pendingRequest, response Response, resultErr error, charge *completionReadCharge) callbackTask {
	return callbackTask{
		session:          s,
		name:             "Completion",
		kind:             callbackTaskCompletion,
		sequence:         sequence,
		pending:          pending,
		response:         response,
		err:              resultErr,
		completionCharge: charge,
	}
}

func (s *Session) releasePending(sequence uint32, pending *pendingRequest) {
	s.mu.Lock()
	if current := s.pending[sequence]; current == pending {
		delete(s.pending, sequence)
	}
	s.unlinkDeadlineLocked(pending)
	s.releaseRequestCreditLocked(pending)
	s.mu.Unlock()
}

func streamFrameSize(payload []byte) (uint64, error) {
	if len(payload) > wire.MaxBodySize {
		return 0, ErrFrameTooLarge
	}
	return uint64(wire.HeaderSize) + uint64(len(payload)), nil
}

func marshalStreamHeader(command wire.CommandID, status wire.CommandStatus, sequence uint32, payloadLen int) ([wire.HeaderSize]byte, error) {
	if payloadLen > wire.MaxBodySize {
		return [wire.HeaderSize]byte{}, ErrFrameTooLarge
	}
	header, err := (wire.Header{
		Length: uint32(wire.HeaderSize + payloadLen), Command: command, Status: status, Sequence: sequence,
	}).MarshalBinary()
	if err != nil {
		if errors.Is(err, wire.ErrFrameTooLarge) {
			return header, ErrFrameTooLarge
		}
		return header, fmt.Errorf("%w: %v", ErrProtocol, err)
	}
	return header, nil
}

func buildStreamFrame(command wire.CommandID, status wire.CommandStatus, sequence uint32, payload []byte) ([]byte, error) {
	if len(payload) > wire.MaxBodySize {
		return nil, ErrFrameTooLarge
	}
	length := wire.HeaderSize + len(payload)
	header, err := (wire.Header{
		Length: uint32(length), Command: command, Status: status, Sequence: sequence,
	}).MarshalBinary()
	if err != nil {
		if errors.Is(err, wire.ErrFrameTooLarge) {
			return nil, ErrFrameTooLarge
		}
		return nil, fmt.Errorf("%w: %v", ErrProtocol, err)
	}
	// append grows from the 10-byte header without zeroing the payload area
	// first (make+copy would memclr then overwrite it; REV-P04).
	frame := append(header[:wire.HeaderSize:wire.HeaderSize], payload...)
	return frame[:length:length], nil
}
