package gofirst

import (
	"context"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

type connectionID uint64

var connectionIDs atomic.Uint64

func nextConnectionID() connectionID {
	for {
		current := connectionIDs.Load()
		if current == ^uint64(0) {
			return 0
		}
		if connectionIDs.CompareAndSwap(current, current+1) {
			return connectionID(current + 1)
		}
	}
}

type connectionInfo struct {
	ID        connectionID
	LocalAddr string
	Peer      bindInfo
	State     string
}

type connection struct{ handle *connectionHandle }

type connectionHandle struct {
	mu    sync.Mutex
	info  connectionInfo
	entry *bindEntry
	stats Stats
}

func (c connection) info() connectionInfo {
	if c.handle == nil {
		return connectionInfo{}
	}
	c.handle.mu.Lock()
	defer c.handle.mu.Unlock()
	return c.handle.info
}

func (c connection) close() {
	if c.handle == nil {
		return
	}
	c.handle.mu.Lock()
	entry := c.handle.entry
	c.handle.mu.Unlock()
	if entry != nil {
		entry.finish(errClosed)
	}
}

type bindRegistry struct {
	mu               sync.Mutex
	limits           bindLimits
	ctx              context.Context
	cancel           context.CancelFunc
	stopped          bool
	entries          map[connectionID]*bindEntry
	systems          map[string]*bindEntry
	preBind          int
	closing          int
	dials            int
	acceptors        int
	setups           int
	readers          int
	writers          int
	reconnects       int
	timers           int
	stopping         bool
	stopGraceDone    <-chan struct{} // Only the initiating Stop can end the reply window.
	stopDone         chan struct{}
	stopErr          error
	terminalCause    error
	messages         *messageOwner
	beforeAdmission  func()
	internalTestHook func(string)
	callbackTestHook func(string)
	reconnectTiming  *reconnectTiming
	internalEvents   []*internalReport
	internalWaiting  []*internalReport
	internalSources  int
	internalReports  int
	internalTurn     bool
	active           int
	closeUsed        int
	closeEvents      []*closeEvent
	changed          chan struct{}
	applicationWake  chan struct{}
	completionWake   chan struct{}
	lifecycleWake    chan struct{}
	workerStop       chan struct{}
	wantClose        bool

	closeHandler     func(connectionInfo, error)
	lifecycleLimit   int
	lifecycleIdle    time.Duration
	lifecycleWorkers int
	lifecycleRunning int

	boundHandler       func(connection)
	boundEvents        []*bindEntry
	applicationLimit   int
	applicationIdle    time.Duration
	applicationWorkers int
	applicationRunning int
}

type bindEntry struct {
	mu            sync.Mutex
	owner         *bindRegistry
	id            connectionID
	conn          net.Conn
	ctx           context.Context
	cancel        context.CancelFunc
	info          connectionInfo
	reserved      bool
	closeCredit   bool
	published     bool
	closed        bool
	internalCause error
	producerDone  bool
	// Reporting source credits below are protected by owner.mu. They outlive
	// network detachment until every local operation and report has finished.
	internalCredit  bool
	internalClosed  bool
	internalActive  int
	internalPending int
	boundPending    bool
	monitoring      bool
	messages        *messageSession
	busyAgreed      bool
	handle          *connectionHandle
	done            chan struct{}
}

type closeEvent struct {
	owner *bindRegistry
	info  connectionInfo
	cause error
	once  sync.Once
}

func (e *closeEvent) complete() {
	e.once.Do(func() {
		e.owner.mu.Lock()
		e.owner.closeUsed--
		e.owner.signalLocked()
		e.owner.mu.Unlock()
	})
}

func newBindRegistry(limits bindLimits, wantClose bool) (*bindRegistry, error) {
	limits, err := normalizeBindLimits(limits)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &bindRegistry{
		limits: limits, ctx: ctx, cancel: cancel, wantClose: wantClose,
		entries: make(map[connectionID]*bindEntry), systems: make(map[string]*bindEntry),
		applicationWake: make(chan struct{}, 1), completionWake: make(chan struct{}, 1),
		lifecycleWake: make(chan struct{}, 1), workerStop: make(chan struct{}),
	}, nil
}

// Subscription and condition checks use the same owner lock as notification.
func (r *bindRegistry) changeLocked() <-chan struct{} {
	if r.changed == nil {
		r.changed = make(chan struct{})
	}
	return r.changed
}

func (r *bindRegistry) signalLocked() {
	if r.changed != nil {
		close(r.changed)
		r.changed = nil
	}
}

func signalWake(wake chan struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}

func (r *bindRegistry) begin(ctx context.Context, conn net.Conn, timeout time.Duration) (*bindEntry, error) {
	info := connectionInfo{LocalAddr: conn.LocalAddr().String(), Peer: bindInfo{RemoteAddr: conn.RemoteAddr().String()}, State: "binding"}
	bindingCtx, cancel := context.WithTimeout(ctx, timeout)
	r.mu.Lock()
	var err error
	switch {
	case r.stopped:
		err = errStopped
	case r.stopping:
		err = ErrStopping
	case bindingCtx.Err() != nil:
		err = bindingCtx.Err()
	case r.preBind >= r.limits.maxPreBind:
		err = errCapacity
	case r.messages != nil && r.messages.handlers.OnInternalError != nil && r.internalSources-r.limits.maxBound >= r.limits.maxPreBind:
		err = errCapacity
	}
	if err != nil {
		r.mu.Unlock()
		cancel()
		_ = conn.Close()
		return nil, err
	}
	id := nextConnectionID()
	if id == 0 {
		r.mu.Unlock()
		cancel()
		_ = conn.Close()
		return nil, fmt.Errorf("%w: ConnectionID space exhausted", errCapacity)
	}
	info.ID = connectionID(id)
	e := &bindEntry{owner: r, id: info.ID, conn: conn, ctx: bindingCtx, cancel: cancel, info: info, done: make(chan struct{})}
	if r.messages != nil && r.messages.handlers.OnInternalError != nil {
		e.internalCredit = true
		r.internalSources++
	}
	r.entries[e.id] = e
	r.preBind++
	r.signalLocked()
	r.mu.Unlock()
	context.AfterFunc(bindingCtx, func() {
		e.mu.Lock()
		binding := !e.published && !e.closed
		if binding {
			e.finishLocked(bindingCtx.Err())
		} else {
			e.mu.Unlock()
		}
	})
	return e, nil
}

func (e *bindEntry) checkLocked() error {
	if e.closed {
		if err := e.ctx.Err(); err != nil {
			return err
		}
		return errClosed
	}
	if e.owner.stopped {
		return errStopped
	}
	if e.owner.stopping {
		return ErrStopping
	}
	if err := e.ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := e.ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

func (e *bindEntry) reserve(peer bindInfo, busy bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.owner
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := e.checkLocked(); err != nil {
		return err
	}
	if e.reserved || e.published {
		return errProtocol
	}
	if _, exists := r.systems[peer.SystemID]; exists {
		return errDuplicate
	}
	if len(r.systems) >= r.limits.maxBound || (r.wantClose && r.closeUsed >= r.limits.closeSlots) {
		return errCapacity
	}
	peer.RemoteAddr = e.info.Peer.RemoteAddr
	e.info.Peer, e.busyAgreed = peer, busy
	e.reserved = true
	r.systems[peer.SystemID] = e
	if r.wantClose {
		e.closeCredit = true
		r.closeUsed++
	}
	r.signalLocked()
	return nil
}

func (e *bindEntry) publish() (connection, error) {
	e.mu.Lock()
	r := e.owner
	r.mu.Lock()
	if err := e.checkLocked(); err != nil {
		r.mu.Unlock()
		e.mu.Unlock()
		return connection{}, err
	}
	if !e.reserved || e.published || r.systems[e.info.Peer.SystemID] != e {
		r.mu.Unlock()
		e.mu.Unlock()
		return connection{}, errProtocol
	}
	e.published = true
	if r.messages != nil {
		e.messages = &messageSession{pending: make(map[uint32]*pendingRequest), writeWake: make(chan struct{}, 1), timerWake: make(chan struct{}, 1), lastActivity: time.Now(), used: Stats{ActiveSessions: 1}}
	}
	e.info.State = "bound"
	e.handle = &connectionHandle{info: e.info, entry: e}
	handle := e.handle
	r.active++
	if r.boundHandler != nil {
		e.boundPending = true
		r.boundEvents = append(r.boundEvents, e)
		r.startBoundWorkersLocked()
	}
	r.signalLocked()
	r.mu.Unlock()
	e.mu.Unlock()
	// The cancellation observer checks publication under the entry lock.
	e.cancel()
	return connection{handle}, nil
}

func (e *bindEntry) releaseProducer() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.producerDone {
		return
	}
	e.owner.mu.Lock()
	e.producerDone = true
	// Keep the admission slot until both handoff and OnBound actually finish.
	if !e.boundPending {
		e.owner.preBind--
	}
	e.releaseInternalSourceLocked()
	e.owner.signalLocked()
	e.owner.mu.Unlock()
}

func (e *bindEntry) finish(cause error) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.finishLocked(cause)
}

// finishLocked consumes the entry lock; socket operations stay outside both locks.
func (e *bindEntry) finishLocked(cause error) {
	e.closed = true
	e.info.State = "closed"
	r := e.owner
	r.mu.Lock()
	if e.internalCause != nil {
		cause = e.internalCause
	} else if r.terminalCause != nil {
		cause = r.terminalCause
	}
	e.closeMessagesLocked(cause)
	delete(r.entries, e.id)
	if e.reserved && r.systems[e.info.Peer.SystemID] == e {
		delete(r.systems, e.info.Peer.SystemID)
	}
	if e.published {
		r.active--
		if e.messages != nil {
			e.messages.used.ActiveSessions = 0
			// An incomplete Unbind can end with a normally retryable transport error.
			if !e.messages.draining {
				r.startReconnectLocked(cause)
			}
		}
	}
	var event *closeEvent
	if e.closeCredit {
		if e.published {
			event = &closeEvent{owner: r, info: e.info, cause: cause}
		} else {
			r.closeUsed--
		}
		e.closeCredit = false
	}
	if e.handle != nil {
		e.handle.mu.Lock()
		e.handle.info = e.info
		e.handle.entry = nil
		e.handle.mu.Unlock()
	}
	conn := e.conn
	e.conn = nil
	r.closing++
	e.signalMessagesLocked()
	r.mu.Unlock()
	e.mu.Unlock()
	e.cancel()
	_ = conn.Close()
	r.callbackCheckpoint("close.publish")
	r.mu.Lock()
	if event != nil {
		r.closeEvents = append(r.closeEvents, event)
		r.startCloseWorkersLocked()
	}
	r.closing--
	e.internalClosed = true
	e.releaseInternalSourceLocked()
	close(e.done)
	r.signalLocked()
	r.mu.Unlock()
}

func (r *bindRegistry) connection(systemID string) (connection, bool) {
	r.mu.Lock()
	e := r.systems[systemID]
	r.mu.Unlock()
	if e == nil {
		return connection{}, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.published || e.closed {
		return connection{}, false
	}
	return connection{e.handle}, true
}

func (r *bindRegistry) stop() { r.stopCause(errStopped) }

func (r *bindRegistry) stopCause(cause error) {
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		return
	}
	r.stopped = true
	close(r.workerStop)
	r.terminalCause = cause
	entries := make([]*bindEntry, 0, len(r.entries))
	for _, e := range r.entries {
		entries = append(entries, e)
	}
	r.signalLocked()
	r.mu.Unlock()
	r.cancel()
	for _, e := range entries {
		e.finish(cause)
	}
}

func (r *bindRegistry) takeClose(ctx context.Context) (*closeEvent, error) {
	for {
		r.mu.Lock()
		if len(r.closeEvents) != 0 {
			e := r.closeEvents[0]
			r.closeEvents[0] = nil
			r.closeEvents = r.closeEvents[1:]
			r.mu.Unlock()
			return e, nil
		}
		changed := r.changeLocked()
		r.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (r *bindRegistry) waitQuiescent(ctx context.Context) error {
	for {
		r.mu.Lock()
		done := r.stopped && len(r.entries) == 0 && r.preBind == 0 && r.closing == 0 && r.dials == 0 && r.acceptors == 0 && r.setups == 0 && r.readers == 0 && r.writers == 0 && r.reconnects == 0 && r.timers == 0 && r.closeUsed == 0 && r.internalReports == 0 && r.internalSources == 0 && r.lifecycleWorkers == 0 && r.applicationWorkers == 0 && (r.messages == nil || r.messages.completionWorkers == 0 && r.messages.used.AsyncSlots == 0 && r.messages.used.ResponseBytes == 0 && r.messages.used.ApplicationBytes == 0)
		changed := r.changeLocked()
		r.mu.Unlock()
		if done {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
