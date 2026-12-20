package core

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// readBufferSize is the fixed per-Session inbound buffer (REV-P02). Bodies
// larger than the buffer are read directly into their owned allocation.
const readBufferSize = 16 << 10

type sessionRole uint8

const (
	sessionRoleClient sessionRole = iota + 1
	sessionRoleServer
)

type callbackClass uint8

const (
	callbackApplication callbackClass = iota + 1
	callbackCompletion
	callbackOnClose
)

type callbackClassMask uint8

const (
	callbackMaskApplication callbackClassMask = 1 << iota
	callbackMaskCompletion
)

type callbackTaskKind uint8

const (
	// callbackTaskFunc runs fn / cancelFn (generic, closure-based).
	callbackTaskFunc callbackTaskKind = iota
	// callbackTaskCompletion delivers one Request's terminal result.
	callbackTaskCompletion
	// callbackTaskRequest delivers one inbound Application Request.
	callbackTaskRequest
)

// callbackTask is one queued user callback. Hot-path Completion and OnRequest
// tasks are typed data rather than closures so dispatch does not allocate
// (REV-P04); other callbacks use fn/cancelFn.
type callbackTask struct {
	session  *Session
	name     string
	kind     callbackTaskKind
	fn       func()
	cancelFn func()

	sequence          uint32
	pending           *pendingRequest
	response          Response
	err               error
	completionCharge  *completionReadCharge
	request           Request
	applicationCharge *applicationReadCharge
}

// runnable reports whether the task has work to execute.
func (t *callbackTask) runnable() bool {
	return t.kind != callbackTaskFunc || t.fn != nil
}

// run executes the task. Resource releases are deferred so they also happen
// when user code panics; the caller owns the panic boundary.
func (t *callbackTask) run() {
	s := t.session
	switch t.kind {
	case callbackTaskCompletion:
		defer s.releasePending(t.sequence, t.pending)
		defer t.completionCharge.release()
		t.pending.completion(t.response, t.err)
	case callbackTaskRequest:
		t.applicationCharge.releaseQueue()
		defer t.applicationCharge.releaseRetained()
		s.handlers.onRequest(s, t.request)
	default:
		t.fn()
	}
}

// cancel releases the resources of a task that will never run.
func (t *callbackTask) cancel() {
	switch t.kind {
	case callbackTaskCompletion:
		t.completionCharge.release()
		t.session.releasePending(t.sequence, t.pending)
	case callbackTaskRequest:
		t.applicationCharge.releaseAll()
	default:
		if t.cancelFn != nil {
			t.cancelFn()
		}
	}
}

// sessionCallbackDispatcher is deliberately private. Implementations must only
// enqueue work and must never invoke user code inline. Owner dispatchers use
// bounded, owner-scoped worker pools.
// sessionCallbackDispatcher must provide nonblocking enqueue operations. Enqueue
// must never execute task.run inline and must preserve per-Session FIFO order
// within each callback class. cancelUnstarted removes only queued tasks and
// invokes their cancel functions exactly once; it never waits for running work.
type sessionCallbackDispatcher interface {
	enqueueApplication(callbackTask) bool
	enqueueCompletion(callbackTask) bool
	enqueueOnClose(callbackTask) bool
	cancelUnstarted(*Session, callbackClassMask)
}

type sessionHandlers struct {
	onBound         OnBoundHandler
	onRequest       OnRequestHandler
	onClose         OnCloseHandler
	onBoundInternal func(*Session)
	onDoneInternal  func(*Session, error)
	logger          Logger
}

type sessionIdentity struct {
	systemID string
	bindType wire.BindType
	role     sessionRole
}

type outboundFrame struct {
	// bytes is the encoded frame, or only its Header when payload is set by
	// an ownership-transfer send (REV-P07); the Writer sends both with writev.
	bytes              []byte
	payload            []byte
	header             [wire.HeaderSize]byte
	applicationCharged bool
	busyResponse       bool
	busyWritten        bool
	control            bool
	barrier            bool
	requestSeq         uint32
	controlSeq         uint32
	bindRequest        bool
	bindResponse       bool
	unbindRequest      bool
	afterWrite         func()
}

// requestRecord co-allocates a Request's pending state and its outbound
// frame descriptor (REV-P04).
// size is the total wire size of the frame (Header plus Body).
func (item *outboundFrame) size() int {
	return len(item.bytes) + len(item.payload)
}

type requestRecord struct {
	pending pendingRequest
	frame   outboundFrame
}

type pendingRequest struct {
	completion     CompletionHandler
	deadline       time.Time
	sequence       uint32
	settled        bool
	writerClaimed  bool
	requestCredit  bool
	creditReleased bool

	// responseCharge accounts the single matched Response (REV-P04: stored
	// here instead of a separate allocation per Response).
	responseCharge completionReadCharge

	// Intrusive deadline-list links (REV-P03); valid while linked.
	linked       bool
	deadlinePrev *pendingRequest
	deadlineNext *pendingRequest
}

type bindDecision struct {
	serverSystemID string
	err            error
}

type bindRequestEvent struct {
	info     BindInfo
	sequence uint32
	decision chan bindDecision
}

type inboundFrame struct {
	frame                 wire.Frame
	applicationCharge     *applicationReadCharge
	completionCharge      *completionReadCharge
	ignoreRequest         bool
	rejectRequest         bool
	ignoreResponse        bool
	completionCapacityErr bool
}

// sessionAccounting holds the Session's share of queue and owner budgets.
type sessionAccounting struct {
	overload                  OverloadStats
	queuedAppBytes            uint64
	queuedAppFrames           uint32
	retainedApplicationBytes  uint64
	retainedCompletionBytes   uint64
	queuedIncomingBytes       uint64
	queuedIncomingFrames      uint32
	pendingBusyResponses      uint32 // includes replies already taken by the writer
	outstandingRequestCredits uint32
	admissionCount            uint32
	resourceAccountingFailed  bool
	queuedControlBytes        uint64
}

// sessionBindExchange tracks the Bind handshake in either role.
type sessionBindExchange struct {
	preBindDeadline     time.Time
	bindDeadline        time.Time
	bindSequence        uint32
	bindRequestWriting  bool
	bindRequestSent     bool
	bindResponseWriting bool
	bindResponseSent    bool
}

// sessionUnbindExchange tracks a locally initiated Graceful Unbind.
type sessionUnbindExchange struct {
	unbindDeadline       time.Time
	unbindSequence       uint32
	unbindRequestWriting bool
	unbindRequestSent    bool
}

// sessionEnquireLinkExchange tracks the idle keepalive probe.
type sessionEnquireLinkExchange struct {
	enquireLinkDeadline     time.Time
	enquireLinkSequence     uint32
	enquireLinkWriting      bool
	enquireLinkQueued       bool
	enquireLinkOutstanding  bool
	enquireLinkResponseSeen bool
}

// Session owns exactly one Reader and one serialized Writer for one TCP
// connection. All mutable protocol state is protected by mu.
// Session is one bound or binding TCP connection with one Reader and one
// serialized Writer. Its exported methods are safe for concurrent use.
type Session struct {
	config     sessionConfig
	conn       net.Conn
	reader     *bufio.Reader // owned by the Reader goroutine
	remoteAddr net.Addr
	role       sessionRole
	resources  *ownerResourceLedger
	dispatcher sessionCallbackDispatcher
	handlers   sessionHandlers

	onCloseCredit          *onCloseEventCharge
	onCloseAdmissionFailed bool

	mu              sync.Mutex
	dispatchMu      sync.Mutex
	panicMu         sync.Mutex
	panicLog        callbackPanicStore
	cond            *sync.Cond
	state           SessionState
	stateSnapshot   atomic.Uint32 // mirrors state for lock-free State()
	systemID        string
	bindType        wire.BindType
	protocolVersion ProtocolVersion
	sequence        wire.SequenceGenerator
	pending         map[uint32]*pendingRequest
	deadlineHead    *pendingRequest // earliest unsettled Request deadline
	deadlineTail    *pendingRequest
	appQueue        []*outboundFrame
	controlQueue    []*outboundFrame
	barrierQueue    []*outboundFrame
	activeWrite     *outboundFrame
	lastActivity    time.Time
	pendingBind     *bindRequestEvent

	// Grouped protocol state (REV-Q03). The groups are embedded, so fields
	// keep their names (s.bindSequence, s.queuedAppBytes, ...); all of them
	// are protected by mu.
	sessionAccounting
	sessionBindExchange
	sessionUnbindExchange
	sessionEnquireLinkExchange
	bindRequests chan bindRequestEvent
	closeCause   error
	closeForced  bool
	started      bool

	wake      chan struct{}
	bound     chan struct{}
	boundOnce sync.Once
	done      chan struct{}
	closing   chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup

	// One callback lane per class, owned by the owner pool's mutex.
	callbackLanes [callbackOnClose + 1]callbackSessionQueue

	// Optional internal benchmark hook; nil on production Sessions.
	deadlineSettlementObserver func(time.Time, time.Time)
}

func newSession(conn net.Conn, config sessionConfig, identity sessionIdentity, dispatcher sessionCallbackDispatcher, handlers sessionHandlers) *Session {
	return newSessionWithResources(conn, config, identity, dispatcher, handlers, newClientResourceLedger(defaultOwnerConfig()))
}

func newSessionWithResources(conn net.Conn, config sessionConfig, identity sessionIdentity, dispatcher sessionCallbackDispatcher, handlers sessionHandlers, resources *ownerResourceLedger) *Session {
	if resources == nil {
		resources = newClientResourceLedger(defaultOwnerConfig())
	}
	s := &Session{
		config:          config,
		conn:            conn,
		role:            identity.role,
		resources:       resources,
		dispatcher:      dispatcher,
		handlers:        handlers,
		state:           SessionStateNew,
		systemID:        identity.systemID,
		bindType:        identity.bindType,
		protocolVersion: config.protocolVersion,
		pending:         make(map[uint32]*pendingRequest),
		bindRequests:    make(chan bindRequestEvent, 1),
		wake:            make(chan struct{}, 1),
		bound:           make(chan struct{}),
		done:            make(chan struct{}),
		closing:         make(chan struct{}),
	}
	if conn != nil {
		s.remoteAddr = conn.RemoteAddr()
		s.reader = bufio.NewReaderSize(conn, readBufferSize)
	}
	if handlers.onClose != nil {
		if resources.reserveOnCloseEvent() {
			s.onCloseCredit = &onCloseEventCharge{owner: resources}
		} else {
			s.onCloseAdmissionFailed = true
		}
	}
	s.cond = sync.NewCond(&s.mu)
	// A zero bind type is a valid uni-directional Bind. Callers that create an
	// already-bound Session must provide the negotiated type explicitly.
	return s
}

func newBoundSession(conn net.Conn, config sessionConfig, identity sessionIdentity, dispatcher sessionCallbackDispatcher, handlers sessionHandlers) *Session {
	return newBoundSessionWithResources(conn, config, identity, dispatcher, handlers, newClientResourceLedger(defaultOwnerConfig()))
}

func newBoundSessionWithResources(conn net.Conn, config sessionConfig, identity sessionIdentity, dispatcher sessionCallbackDispatcher, handlers sessionHandlers, resources *ownerResourceLedger) *Session {
	if conn == nil {
		return nil
	}
	s := newSessionWithResources(conn, config, identity, dispatcher, handlers, resources)
	if s.onCloseAdmissionFailed {
		_ = conn.Close()
		return nil
	}
	s.mu.Lock()
	s.setStateLocked(SessionStateBound)
	s.lastActivity = time.Now()
	s.mu.Unlock()
	s.boundOnce.Do(func() { close(s.bound) })
	s.dispatchBound()
	s.start()
	return s
}

func newClientBindingSession(conn net.Conn, config sessionConfig, bind wire.Bind, bindTimeout time.Duration, dispatcher sessionCallbackDispatcher, handlers sessionHandlers) (*Session, error) {
	return newClientBindingSessionWithResources(
		conn, config, bind, bindTimeout, dispatcher, handlers,
		newClientResourceLedger(defaultOwnerConfig()),
	)
}

func newClientBindingSessionWithResources(
	conn net.Conn,
	config sessionConfig,
	bind wire.Bind,
	bindTimeout time.Duration,
	dispatcher sessionCallbackDispatcher,
	handlers sessionHandlers,
	resources *ownerResourceLedger,
) (*Session, error) {
	if conn == nil {
		return nil, newConfigError("connection", "<nil>", "must be non-nil")
	}
	if bindTimeout <= 0 {
		return nil, newConfigError("bind_response_timeout", bindTimeout.String(), "must be a positive duration")
	}
	// Validate and serialize the Bind before creating the Session so an
	// invalid identity returns an error without taking ownership of conn.
	// A newly constructed Session starts its sequence generator at one.
	const firstSequence uint32 = 1
	encodeBind := wire.EncodeBindRequest
	if config.protocolVersion == ProtocolVersionV2 {
		encodeBind = wire.EncodeBindRequestV2
	}
	frame, err := encodeBind(firstSequence, bind)
	if err != nil {
		return nil, err
	}
	s := newSessionWithResources(
		conn,
		config,
		sessionIdentity{bindType: bind.Type, role: sessionRoleClient},
		dispatcher,
		handlers,
		resources,
	)
	if s.onCloseAdmissionFailed {
		_ = conn.Close()
		return nil, ErrCapacity
	}
	s.mu.Lock()
	sequence := s.nextSequenceLocked()
	// Update only the Sequence in the prevalidated, already-encoded Frame.
	// This also remains correct if the Session's initial sequence policy
	// changes later, without allocating a second Bind Body or Frame.
	binary.BigEndian.PutUint32(frame[6:10], sequence)
	s.setStateLocked(SessionStateBinding)
	s.bindSequence = sequence
	s.bindDeadline = time.Now().Add(bindTimeout)
	err = s.enqueueControlLocked(&outboundFrame{bytes: frame, control: true, bindRequest: true})
	s.mu.Unlock()
	if err != nil {
		s.onCloseCredit.release()
		_ = conn.Close()
		return nil, err
	}
	s.start()
	s.signalControl()
	return s, nil
}

func newServerPreBindSession(conn net.Conn, config sessionConfig, acceptedAt time.Time, preBindTimeout time.Duration, dispatcher sessionCallbackDispatcher, handlers sessionHandlers) (*Session, error) {
	resources := newServerResourceLedger(defaultOwnerConfig(), defaultServerConfig())
	return newServerPreBindSessionWithResources(conn, config, acceptedAt, preBindTimeout, dispatcher, handlers, resources)
}

func newServerPreBindSessionWithResources(conn net.Conn, config sessionConfig, acceptedAt time.Time, preBindTimeout time.Duration, dispatcher sessionCallbackDispatcher, handlers sessionHandlers, resources *ownerResourceLedger) (*Session, error) {
	s, err := newServerPreBindSessionUnstarted(conn, config, acceptedAt, preBindTimeout, dispatcher, handlers, resources)
	if err != nil {
		return nil, err
	}
	s.start()
	s.signalControl()
	return s, nil
}

// newServerPreBindSessionUnstarted prepares a Pre-Bind Session without starting
// its Reader/Writer/Control goroutines. Server registers ownership before start.
func newServerPreBindSessionUnstarted(conn net.Conn, config sessionConfig, acceptedAt time.Time, preBindTimeout time.Duration, dispatcher sessionCallbackDispatcher, handlers sessionHandlers, resources *ownerResourceLedger) (*Session, error) {
	if conn == nil {
		return nil, newConfigError("connection", "<nil>", "must be non-nil")
	}
	if preBindTimeout <= 0 {
		return nil, newConfigError("prebind_handshake_timeout", preBindTimeout.String(), "must be a positive duration")
	}
	if acceptedAt.IsZero() {
		acceptedAt = time.Now()
	}
	s := newSessionWithResources(conn, config, sessionIdentity{role: sessionRoleServer}, dispatcher, handlers, resources)
	if s.onCloseAdmissionFailed {
		return nil, ErrCapacity
	}
	s.preBindDeadline = acceptedAt.Add(preBindTimeout)
	return s, nil
}

func (s *Session) start() {
	s.mu.Lock()
	if s.started || s.state >= SessionStateClosing {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.wg.Add(3)
	s.mu.Unlock()

	go s.readerLoop()
	go s.writerLoop()
	go s.controlLoop()
}

func (s *Session) waitBound(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	// A completed Bind wins over a Context cancellation observed afterward.
	select {
	case <-s.bound:
		return nil
	default:
	}
	select {
	case <-s.bound:
		return nil
	case <-s.done:
		return s.Err()
	case <-ctx.Done():
		select {
		case <-s.bound:
			return nil
		default:
		}
		s.mu.Lock()
		bound := s.state == SessionStateBound
		s.mu.Unlock()
		if bound {
			// markBound publishes internal generation state before closing
			// bound; do not tear down a successfully negotiated Session just
			// because the caller Context expires during that publication.
			<-s.bound
			return nil
		}
		s.beginClose(ctx.Err(), true)
		<-s.done
		return ctx.Err()
	}
}

func (s *Session) waitBindRequest(ctx context.Context) (bindRequestEvent, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case event := <-s.bindRequests:
		return event, nil
	case <-s.closing:
		if err := s.Err(); err != nil {
			return bindRequestEvent{}, err
		}
		return bindRequestEvent{}, ErrClosed
	case <-ctx.Done():
		s.beginClose(ctx.Err(), true)
		<-s.done
		return bindRequestEvent{}, ctx.Err()
	}
}

// completeBind is called by the Server orchestration layer after its
// BindValidator and duplicate-SystemID admission checks have completed.
func (s *Session) completeBind(event bindRequestEvent, serverSystemID string, admissionErr error) error {
	s.mu.Lock()
	if s.state != SessionStateNew || s.pendingBind == nil || s.pendingBind.decision != event.decision {
		s.mu.Unlock()
		return ErrClosing
	}
	if !s.preBindDeadline.IsZero() && !time.Now().Before(s.preBindDeadline) {
		s.mu.Unlock()
		s.beginClose(ErrBindTimeout, true)
		return ErrBindTimeout
	}
	s.pendingBind = nil
	s.mu.Unlock()

	select {
	case event.decision <- bindDecision{serverSystemID: serverSystemID, err: admissionErr}:
		return nil
	case <-s.closing:
		return ErrClosed
	}
}

func (s *Session) markBound(systemID string, bindType wire.BindType) {
	s.dispatchMu.Lock()
	s.mu.Lock()
	if s.state != SessionStateBinding {
		s.mu.Unlock()
		s.dispatchMu.Unlock()
		return
	}
	s.setStateLocked(SessionStateBound)
	s.systemID = systemID
	s.bindType = bindType
	s.lastActivity = time.Now()
	s.preBindDeadline = time.Time{}
	s.bindDeadline = time.Time{}
	s.mu.Unlock()

	if s.handlers.onBoundInternal != nil {
		s.handlers.onBoundInternal(s)
	}
	s.boundOnce.Do(func() { close(s.bound) })
	accepted := true
	if s.handlers.onBound != nil {
		task := callbackTask{
			session: s,
			name:    "OnBound",
			fn:      func() { s.handlers.onBound(s) },
		}
		accepted = s.enqueueCallbackWithDispatchLock(callbackApplication, task)
	}
	s.dispatchMu.Unlock()
	s.signalControl()
	if !accepted {
		s.beginClose(ErrCapacity, true)
	}
}

func (s *Session) dispatchBound() {
	if s.handlers.onBound == nil {
		return
	}
	task := callbackTask{
		session: s,
		name:    "OnBound",
		fn:      func() { s.handlers.onBound(s) },
	}
	if !s.enqueueCallback(callbackApplication, task) {
		s.beginClose(ErrCapacity, true)
	}
}

func (s *Session) enqueueCallback(class callbackClass, task callbackTask) bool {
	s.dispatchMu.Lock()
	defer s.dispatchMu.Unlock()
	return s.enqueueCallbackWithDispatchLock(class, task)
}

// enqueueCallbackWithDispatchLock requires dispatchMu. It serializes callback
// admission with Unbind and Forced Close state transitions.
func (s *Session) enqueueCallbackWithDispatchLock(class callbackClass, task callbackTask) bool {
	// Forced Close rejects only Application callbacks, so only that class
	// needs the state check (and the extra mu acquisition).
	if class == callbackApplication {
		s.mu.Lock()
		forcedClose := s.state >= SessionStateClosing && s.closeForced
		s.mu.Unlock()
		if forcedClose {
			task.cancel()
			return false
		}
	}
	return s.enqueueCallbackCheckedWithDispatchLock(class, task)
}

// enqueueCallbackCheckedWithDispatchLock requires dispatchMu and a caller that
// has already excluded Forced Close for an Application task under that same
// dispatchMu hold (beginClose cannot run in between).
func (s *Session) enqueueCallbackCheckedWithDispatchLock(class callbackClass, task callbackTask) bool {
	if s.dispatcher == nil {
		task.cancel()
		return false
	}
	var accepted bool
	switch class {
	case callbackApplication:
		accepted = s.dispatcher.enqueueApplication(task)
	case callbackCompletion:
		accepted = s.dispatcher.enqueueCompletion(task)
	case callbackOnClose:
		accepted = s.dispatcher.enqueueOnClose(task)
	}
	if !accepted {
		task.cancel()
	}
	return accepted
}

// addPendingLocked registers an admitted Request and links it into the
// deadline list ordered by deadline. A Session's RequestTimeout is constant
// and admissions are serialized by mu, so a new Request normally appends at
// the tail in O(1); the backward walk only keeps the order correct otherwise.
// It reports whether the Request became the earliest deadline.
func (s *Session) addPendingLocked(sequence uint32, pending *pendingRequest) bool {
	pending.sequence = sequence
	s.pending[sequence] = pending
	if pending.settled || pending.linked {
		return false
	}
	after := s.deadlineTail
	for after != nil && after.deadline.After(pending.deadline) {
		after = after.deadlinePrev
	}
	pending.linked = true
	pending.deadlinePrev = after
	if after == nil {
		pending.deadlineNext = s.deadlineHead
		s.deadlineHead = pending
	} else {
		pending.deadlineNext = after.deadlineNext
		after.deadlineNext = pending
	}
	if pending.deadlineNext == nil {
		s.deadlineTail = pending
	} else {
		pending.deadlineNext.deadlinePrev = pending
	}
	return s.deadlineHead == pending
}

// settlePendingLocked marks a Request terminal and removes it from the
// deadline list; its map entry remains until the Completion releases it.
func (s *Session) settlePendingLocked(pending *pendingRequest) {
	pending.settled = true
	s.unlinkDeadlineLocked(pending)
}

func (s *Session) unlinkDeadlineLocked(pending *pendingRequest) {
	if !pending.linked {
		return
	}
	if pending.deadlinePrev == nil {
		s.deadlineHead = pending.deadlineNext
	} else {
		pending.deadlinePrev.deadlineNext = pending.deadlineNext
	}
	if pending.deadlineNext == nil {
		s.deadlineTail = pending.deadlinePrev
	} else {
		pending.deadlineNext.deadlinePrev = pending.deadlinePrev
	}
	pending.deadlinePrev = nil
	pending.deadlineNext = nil
	pending.linked = false
}

// resetPendingLocked drops every pending Request record and the deadline list.
func (s *Session) resetPendingLocked() {
	for p := s.deadlineHead; p != nil; {
		next := p.deadlineNext
		p.deadlinePrev, p.deadlineNext, p.linked = nil, nil, false
		p = next
	}
	s.deadlineHead, s.deadlineTail = nil, nil
	s.pending = make(map[uint32]*pendingRequest)
}

// setStateLocked updates state and its lock-free mirror; requires mu.
func (s *Session) setStateLocked(state SessionState) {
	s.state = state
	s.stateSnapshot.Store(uint32(state))
}

func (s *Session) signalControl() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Session) nextSequenceLocked() uint32 {
	// At most the bounded per-Session Request population plus three control
	// sequences can be live. The extra attempts cover a wraparound collision.
	for attempts := 0; attempts <= len(s.pending)+4; attempts++ {
		sequence := s.sequence.Next()
		if !s.isSequenceInUseLocked(sequence) {
			return sequence
		}
	}
	return 0
}

func (s *Session) enqueueControlLocked(item *outboundFrame) error {
	if item == nil || !item.control || len(item.bytes) == 0 {
		return ErrProtocol
	}
	next, ok := checkedAddUint64(s.queuedControlBytes, uint64(len(item.bytes)))
	if !ok || next > s.config.maxQueuedControlBytes {
		return ErrCapacity
	}
	s.queuedControlBytes = next
	if item.barrier {
		s.barrierQueue = append(s.barrierQueue, item)
	} else {
		s.controlQueue = append(s.controlQueue, item)
	}
	s.cond.Signal()
	return nil
}

// reserveIncomingApplicationLocked charges a Request after the reader checks
// the incoming frame-count limit under the same lock.
func (s *Session) reserveIncomingApplicationLocked(frameBytes uint64) (*applicationReadCharge, error) {
	if frameBytes == 0 {
		return nil, ErrProtocol
	}
	nextQueueBytes, ok := checkedAddUint64(s.queuedIncomingBytes, frameBytes)
	if !ok || nextQueueBytes > s.config.maxQueuedIncomingBytes {
		return nil, ErrCapacity
	}
	nextRetainedBytes, ok := checkedAddUint64(s.retainedApplicationBytes, frameBytes)
	if !ok || nextRetainedBytes > s.config.maxRetainedApplicationBytes {
		return nil, ErrCapacity
	}
	if s.resources == nil {
		return nil, ErrCapacity
	}
	if err := s.resources.reserveApplicationFrame(frameBytes); err != nil {
		//NOTE: Shared capacity failures still close only this Session.
		return nil, ErrCapacity
	}
	s.queuedIncomingBytes = nextQueueBytes
	s.queuedIncomingFrames++
	s.retainedApplicationBytes = nextRetainedBytes
	return &applicationReadCharge{session: s, bytes: frameBytes}, nil
}

func (s *Session) reserveCompletionLocked(pending *pendingRequest, frameBytes uint64) *completionReadCharge {
	if frameBytes == 0 || pending == nil {
		return nil
	}
	nextRetainedBytes, ok := checkedAddUint64(s.retainedCompletionBytes, frameBytes)
	if !ok || nextRetainedBytes > s.config.maxRetainedCompletionBytes {
		return nil
	}
	if s.resources == nil || !s.resources.reserveRetainedCompletion(frameBytes) {
		return nil
	}
	s.retainedCompletionBytes = nextRetainedBytes
	pending.responseCharge = completionReadCharge{session: s, bytes: frameBytes}
	return &pending.responseCharge
}

func (s *Session) reserveOutgoingApplicationLocked(frameBytes uint64) error {
	return s.reserveOutgoingLocked(frameBytes, false)
}

// reserveOutgoingRequestLocked reserves an outgoing Request frame and its
// Request credit (Session and owner) with one owner-ledger transaction.
func (s *Session) reserveOutgoingRequestLocked(frameBytes uint64) error {
	return s.reserveOutgoingLocked(frameBytes, true)
}

func (s *Session) reserveOutgoingLocked(frameBytes uint64, withRequest bool) error {
	if frameBytes == 0 {
		return ErrProtocol
	}
	if s.queuedAppFrames >= s.config.maxOutgoingApplicationFrames {
		return ErrQueueFull
	}
	nextQueueBytes, ok := checkedAddUint64(s.queuedAppBytes, frameBytes)
	if !ok || nextQueueBytes > s.config.maxQueuedOutgoingBytes {
		return ErrQueueFull
	}
	nextRetainedBytes, ok := checkedAddUint64(s.retainedApplicationBytes, frameBytes)
	if !ok || nextRetainedBytes > s.config.maxRetainedApplicationBytes {
		return ErrCapacity
	}
	if s.resources == nil {
		return ErrCapacity
	}
	if withRequest {
		sessionRequestAvailable := s.outstandingRequestCredits < s.config.maxOutstandingRequests
		if err := s.resources.reserveApplicationFrameWithRequest(frameBytes, sessionRequestAvailable); err != nil {
			return err
		}
		s.outstandingRequestCredits++
	} else if err := s.resources.reserveApplicationFrame(frameBytes); err != nil {
		return err
	}
	s.queuedAppBytes = nextQueueBytes
	s.queuedAppFrames++
	s.retainedApplicationBytes = nextRetainedBytes
	return nil
}

// releaseOutgoingApplicationReservationLocked releases a reservation that has
// not yet been transferred to an outboundFrame.
func (s *Session) releaseOutgoingApplicationReservationLocked(frameBytes uint64) {
	if frameBytes == 0 {
		return
	}
	if next, ok := checkedSubUint64(s.queuedAppBytes, frameBytes); ok {
		s.queuedAppBytes = next
	} else {
		s.resourceAccountingFailed = true
	}
	if s.queuedAppFrames > 0 {
		s.queuedAppFrames--
	} else {
		s.resourceAccountingFailed = true
	}
	if next, ok := checkedSubUint64(s.retainedApplicationBytes, frameBytes); ok {
		s.retainedApplicationBytes = next
	} else {
		s.resourceAccountingFailed = true
	}
	if s.resources == nil || !s.resources.releaseApplicationFrame(frameBytes) {
		s.resourceAccountingFailed = true
	}
}

func (s *Session) enqueueApplicationLocked(item *outboundFrame) error {
	if item == nil || item.control || len(item.bytes) == 0 || !item.applicationCharged {
		return ErrProtocol
	}
	s.appendApplicationLocked(item)
	return nil
}

// Normal frames and transport refusals share one FIFO but have separate budgets.
func (s *Session) appendApplicationLocked(item *outboundFrame) {
	s.appQueue = append(s.appQueue, item)
	s.cond.Signal()
}

// maxPendingBusyResponses caps the extra header-only replies per Session.
// The allowance fits the default 128 outstanding Requests of a tracked sender.
const maxPendingBusyResponses = 128

// enqueueBusyResponse uses the existing writer without spending Application or
// Control budget. The reader can keep going even when the writer is blocked.
func (s *Session) enqueueBusyResponse(sequence uint32) error {
	//NOTE: Stop adding replies at Unbind or Close. Drop this reply if its own allowance is full.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != SessionStateBound || s.pendingBusyResponses >= maxPendingBusyResponses {
		s.dropBusyLocked()
		return nil
	}

	//NOTE: Encode only the header, with the original Request sequence and no payload.
	item := &outboundFrame{busyResponse: true}
	if err := newOutboundStream(
		item,
		wire.CommandStreamResponse,
		wire.CommandStatus(StatusBusy),
		sequence,
		nil,
		true,
	); err != nil {
		return err
	}

	s.pendingBusyResponses++
	s.appendApplicationLocked(item)
	return nil
}

func (s *Session) dropBusyLocked() {
	s.overload.BusyResponsesDropped++
	s.resources.busyResponsesDropped.Add(1)
}

func (s *Session) releaseFrameChargeLocked(item *outboundFrame) {
	if item == nil {
		return
	}
	if item.control {
		if next, ok := checkedSubUint64(s.queuedControlBytes, uint64(len(item.bytes))); ok {
			s.queuedControlBytes = next
		} else {
			s.resourceAccountingFailed = true
		}
		return
	}

	//NOTE: Return the busy reply slot on write or discard, without changing Application counts.
	if item.busyResponse {
		if s.pendingBusyResponses > 0 {
			s.pendingBusyResponses--
			if item.busyWritten {
				s.overload.BusyResponsesSent++
				s.resources.busyResponsesSent.Add(1)
			} else {
				s.dropBusyLocked()
			}
		} else {
			s.resourceAccountingFailed = true
		}
		return
	}

	if !item.applicationCharged {
		return
	}
	s.releaseOutgoingApplicationReservationLocked(uint64(item.size()))
	item.applicationCharged = false
	// Drop the frame bytes once uncharged: a Request's descriptor lives as
	// long as its pending record, and retained bytes must not outlive their
	// accounting (or keep an owned payload alive).
	item.bytes, item.payload = nil, nil
}

func (s *Session) releaseRequestAdmissionLocked() {
	if s.outstandingRequestCredits > 0 {
		s.outstandingRequestCredits--
	} else {
		s.resourceAccountingFailed = true
	}
	if s.resources == nil || !s.resources.releaseRequest() {
		s.resourceAccountingFailed = true
	}
}

func (s *Session) releaseRequestCreditLocked(pending *pendingRequest) {
	if pending == nil || !pending.requestCredit || pending.creditReleased {
		return
	}
	pending.creditReleased = true
	s.releaseRequestAdmissionLocked()
}

func (s *Session) finishAdmissionLocked() {
	if s.admissionCount == 0 {
		s.resourceAccountingFailed = true
		return
	}
	s.admissionCount--
	s.cond.Broadcast()
}

func (s *Session) removeQueuedControlSequenceLocked(sequence uint32) bool {
	if sequence == 0 {
		return false
	}
	for i, item := range s.controlQueue {
		if item.controlSeq != sequence {
			continue
		}
		s.releaseFrameChargeLocked(item)
		copy(s.controlQueue[i:], s.controlQueue[i+1:])
		s.controlQueue[len(s.controlQueue)-1] = nil
		s.controlQueue = s.controlQueue[:len(s.controlQueue)-1]
		s.cond.Broadcast()
		return true
	}
	return false
}

func (s *Session) removeQueuedRequestLocked(sequence uint32) bool {
	for i, item := range s.appQueue {
		if item.requestSeq != sequence {
			continue
		}
		s.releaseFrameChargeLocked(item)
		copy(s.appQueue[i:], s.appQueue[i+1:])
		s.appQueue[len(s.appQueue)-1] = nil
		s.appQueue = s.appQueue[:len(s.appQueue)-1]
		s.cond.Broadcast()
		return true
	}
	return false
}

func (s *Session) isClosingLocked() bool {
	return s.state >= SessionStateClosing
}

func (s *Session) beginClose(cause error, forced bool) {
	s.closeOnce.Do(func() {
		s.dispatchMu.Lock()
		s.mu.Lock()
		s.setStateLocked(SessionStateClosing)
		s.closeCause = cause
		s.closeForced = forced
		close(s.closing)

		// Every locally accepted Request owns exactly one eventual Completion.
		// Forced Close only cancels unstarted Application callbacks; it never
		// cancels or releases Completion responsibility prematurely.
		terminalErr := cause
		if terminalErr == nil {
			terminalErr = ErrClosed
		}
		var terminalTasks []callbackTask
		for sequence, pending := range s.pending {
			if pending.settled {
				continue
			}
			s.settlePendingLocked(pending)
			terminalTasks = append(terminalTasks, s.completionTaskLocked(
				sequence, pending, Response{Sequence: sequence}, terminalErr,
			))
		}

		for _, item := range s.appQueue {
			s.releaseFrameChargeLocked(item)
		}
		for _, item := range s.controlQueue {
			s.releaseFrameChargeLocked(item)
		}
		for _, item := range s.barrierQueue {
			s.releaseFrameChargeLocked(item)
		}
		s.appQueue = nil
		s.controlQueue = nil
		s.barrierQueue = nil
		s.preBindDeadline = time.Time{}
		s.bindDeadline = time.Time{}
		s.unbindDeadline = time.Time{}
		s.enquireLinkDeadline = time.Time{}
		s.clearProbeLocked()
		s.bindRequestWriting = false
		s.bindRequestSent = false
		s.bindResponseWriting = false
		s.bindResponseSent = false
		s.unbindRequestWriting = false
		s.unbindRequestSent = false
		s.pendingBind = nil
		s.cond.Broadcast()
		conn := s.conn
		s.mu.Unlock()

		if conn != nil {
			_ = conn.Close()
		}
		if s.dispatcher != nil {
			s.dispatcher.cancelUnstarted(s, callbackMaskApplication)
		}
		for _, task := range terminalTasks {
			s.enqueueCallbackWithDispatchLock(callbackCompletion, task)
		}
		s.dispatchMu.Unlock()
		s.signalControl()
		go s.finishClose()
	})
}

func (s *Session) finishClose() {
	s.wg.Wait()
	s.mu.Lock()
	for s.admissionCount != 0 {
		s.cond.Wait()
	}
	s.setStateLocked(SessionStateClosed)
	cause := s.closeCause
	s.resetPendingLocked()
	s.appQueue = nil
	s.controlQueue = nil
	s.barrierQueue = nil
	s.activeWrite = nil
	s.mu.Unlock()

	if s.handlers.onDoneInternal != nil {
		s.handlers.onDoneInternal(s, cause)
	}
	close(s.done)
	if s.handlers.onClose != nil && s.onCloseCredit != nil {
		// Reservation was made before this Session was admitted. Transfer
		// the same credit to the post-Done callback; never re-reserve.
		credit := s.onCloseCredit
		task := callbackTask{
			session: s,
			name:    "OnClose",
			fn: func() {
				defer credit.release()
				s.handlers.onClose(s, cause)
			},
			cancelFn: credit.release,
		}
		s.enqueueCallback(callbackOnClose, task)
	}
}

func (s *Session) failRead(err error) {
	if err == nil {
		err = ErrProtocol
	}
	var terminal error
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		terminal = newOperationError("frame assembly", context.DeadlineExceeded)
	} else {
		terminal = newOperationError("read", err)
	}
	s.beginClose(terminal, true)
}
