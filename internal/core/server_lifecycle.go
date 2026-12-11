package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"syscall"
	"time"
)

// Start opens the configured TCP listener and returns after the Accept loop is
// ready. A Server is terminal after Stop and cannot be restarted.
func (s *Server) Start() error {
	if s == nil {
		return ErrClosed
	}
	s.startMu.Lock()
	defer s.startMu.Unlock()

	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return ErrClosed
	}
	if s.started {
		// A terminal Accept failure is observable even if Start is called
		// again. The existing listener cannot be silently resurrected.
		err := s.acceptErr
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()

	listener := s.config.listener
	if listener == nil {
		var err error
		listener, err = net.Listen("tcp", s.config.listenAddress)
		if err != nil {
			return fmt.Errorf("neta: listen: %w", err)
		}
	}

	ready := make(chan struct{})
	acceptDone := make(chan struct{})
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		_ = listener.Close()
		return ErrClosed
	}
	s.listener = listener
	s.addr = listener.Addr()
	s.acceptDone = acceptDone
	s.started = true
	s.mu.Unlock()

	go s.acceptLoop(listener, ready, acceptDone)
	<-ready
	s.mu.Lock()
	stopping := s.stopping
	s.mu.Unlock()
	if stopping {
		return ErrClosed
	}
	return nil
}

// Addr returns the actual listener address, or nil before a successful Start.
func (s *Server) Addr() net.Addr {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

// AcceptDone closes when the Server's Accept loop exits, either after Stop or
// because of a terminal listener error. It is nil before Start. Wait for it
// before inspecting AcceptErr when monitoring a running Server.
func (s *Server) AcceptDone() <-chan struct{} {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acceptDone
}

// AcceptErr returns the first fatal listener Accept error, or nil while the
// listener is healthy or after a normal Stop. An Accept error stops admission
// of new sockets; already-bound Sessions continue until the owner calls Stop.
// A failed Server is terminal: create a new Server to listen again.
func (s *Server) AcceptErr() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acceptErr
}

// Session returns the Bound Session whose peer presented systemID, if any.
// Use it to route Server-originated Requests without keeping a registry.
func (s *Server) Session(systemID string) (*Session, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	session := s.boundIDs[systemID]
	s.mu.Unlock()
	if session == nil || session.State() != SessionStateBound {
		return nil, false
	}
	return session, true
}

// Sessions returns a snapshot of the currently Bound Sessions in no
// particular order. A Session may close at any time after the snapshot.
func (s *Server) Sessions() []*Session {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	sessions := make([]*Session, 0, len(s.boundIDs))
	for _, session := range s.boundIDs {
		sessions = append(sessions, session)
	}
	s.mu.Unlock()
	bound := sessions[:0]
	for _, session := range sessions {
		if session.State() == SessionStateBound {
			bound = append(bound, session)
		}
	}
	return bound
}

func (s *Server) acceptLoop(listener net.Listener, ready chan<- struct{}, done chan<- struct{}) {
	close(ready)
	defer close(done)

	var acceptBackoff time.Duration
	for {
		conn, err := listener.Accept()
		if err != nil {
			s.mu.Lock()
			stopping := s.stopping
			s.mu.Unlock()
			if stopping {
				return
			}
			if retryableAcceptError(err) {
				// Capped exponential backoff, as in net/http, so a sustained
				// resource shortage (for example EMFILE) does not spin.
				acceptBackoff = nextAcceptBackoff(acceptBackoff)
				if logger := s.config.owner.logger; logger != nil {
					logger.Warn("neta: accept failed; retrying", "error", err, "backoff", acceptBackoff)
				}
				timer := time.NewTimer(acceptBackoff)
				<-timer.C
				continue
			}
			// Even net.ErrClosed is unexpected if Stop did not close this
			// listener. Publish the failure before AcceptDone is closed.
			if logger := s.config.owner.logger; logger != nil {
				logger.Error("neta: accept stopped", "error", err)
			}
			s.mu.Lock()
			if !s.stopping && s.acceptErr == nil {
				s.acceptErr = fmt.Errorf("neta: accept: %w", err)
			}
			s.mu.Unlock()
			_ = listener.Close()
			return
		}

		acceptBackoff = 0
		acceptedAt := time.Now()
		s.mu.Lock()
		if s.stopping {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		if s.pendingSockets >= s.config.maxPendingPreBindSessions {
			s.mu.Unlock()
			_ = conn.Close()
			continue
		}
		remoteIP := ""
		if s.config.maxPendingPreBindPerIP != 0 {
			remoteIP = addrIP(conn.RemoteAddr())
			if s.pendingPerIP[remoteIP] >= s.config.maxPendingPreBindPerIP {
				s.mu.Unlock()
				_ = conn.Close()
				if logger := s.config.owner.logger; logger != nil {
					logger.Warn("neta: pre-bind per-IP limit reached; connection closed", "remote_ip", remoteIP)
				}
				continue
			}
			if s.pendingPerIP == nil {
				s.pendingPerIP = make(map[string]uint32)
			}
			s.pendingPerIP[remoteIP]++
		}
		s.pendingSockets++
		s.mu.Unlock()

		handlers := sessionHandlers{
			onBound:         s.config.onBound,
			onRequest:       s.config.onRequest,
			onClose:         s.config.onClose,
			onBoundInternal: s.sessionBecameBound,
			onDoneInternal:  s.sessionDone,
			logger:          s.config.owner.logger,
		}
		session, err := newServerPreBindSessionUnstarted(
			conn,
			s.config.session,
			acceptedAt,
			s.config.preBindHandshakeTimeout,
			s.callbacks,
			handlers,
			s.resources,
		)
		if err != nil {
			_ = conn.Close()
			s.releasePendingSocket(remoteIP)
			continue
		}

		s.mu.Lock()
		if s.stopping {
			s.mu.Unlock()
			session.onCloseCredit.release()
			_ = conn.Close()
			s.releasePendingSocket(remoteIP)
			return
		}
		s.sessions[session] = struct{}{}
		s.preBind[session] = struct{}{}
		s.mu.Unlock()

		session.start()
		session.signalControl()
		go s.handleBind(session)
	}
}

const (
	minAcceptBackoff = 5 * time.Millisecond
	maxAcceptBackoff = time.Second
)

func nextAcceptBackoff(previous time.Duration) time.Duration {
	if previous <= 0 {
		return minAcceptBackoff
	}
	if next := 2 * previous; next < maxAcceptBackoff {
		return next
	}
	return maxAcceptBackoff
}

// retryableAcceptError reports whether Accept may succeed later on the same
// listener. net.Error.Temporary is deprecated; resource exhaustion errors are
// identified explicitly, and a Timeout from a listener deadline is retryable.
func retryableAcceptError(err error) bool {
	if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) ||
		errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.ENOMEM) ||
		errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func (s *Server) releasePendingSocket(remoteIP string) {
	s.mu.Lock()
	s.releasePendingSocketLocked(remoteIP)
	s.mu.Unlock()
}

// releasePendingSocketLocked returns one global Pre-Bind slot and, when the
// per-IP limit is enabled, the slot of remoteIP.
func (s *Server) releasePendingSocketLocked(remoteIP string) {
	if s.pendingSockets > 0 {
		s.pendingSockets--
	}
	if s.config.maxPendingPreBindPerIP == 0 {
		return
	}
	if n := s.pendingPerIP[remoteIP]; n > 1 {
		s.pendingPerIP[remoteIP] = n - 1
	} else {
		delete(s.pendingPerIP, remoteIP)
	}
}

// preBindIP is the key used by the per-IP Pre-Bind limit for an admitted Session.
func (s *Server) preBindIP(session *Session) string {
	if s.config.maxPendingPreBindPerIP == 0 {
		return ""
	}
	return addrIP(session.RemoteAddr())
}

func addrIP(addr net.Addr) string {
	switch a := addr.(type) {
	case *net.TCPAddr:
		return a.IP.String()
	case nil:
		return ""
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}

// handleBind runs one bounded Pre-Bind admission flow per accepted Session.
// The number of these supervisors is bounded by MaxPendingPreBindSessions.
func (s *Server) handleBind(session *Session) {
	event, err := session.waitBindRequest(context.Background())
	if err != nil {
		return
	}

	var admissionErr error
	if s.config.bindValidator != nil {
		// Session timeouts free socket credits, not user-function execution.
		// Retain validator credits across expired Session generations.
		select {
		case <-session.closing:
			return
		case s.validatorSlots <- struct{}{}:
		}
		defer func() { <-s.validatorSlots }()
		select {
		case <-session.closing:
			return
		default:
		}
		session.invokeUserCallback("BindValidator", func() {
			admissionErr = s.config.bindValidator(event.info)
		})
		select {
		case <-session.closing:
			return
		default:
		}
	}
	if admissionErr == nil {
		admissionErr = s.reserveBoundIdentity(session, event.info.SystemID)
	}
	if err := session.completeBind(event, "", admissionErr); err != nil {
		session.Close()
	}
}

func (s *Server) reserveBoundIdentity(session *Session, systemID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return ErrClosing
	}
	// A slow validator can return after sessionDone removed this Session.
	// Refuse re-admission after cleanup, or the ID would remain reserved.
	if _, registered := s.sessions[session]; !registered {
		return ErrClosing
	}
	if existing := s.boundIDs[systemID]; existing != nil {
		return fmt.Errorf("%w: duplicate SystemID %q", ErrBindRejected, systemID)
	}
	if existing := s.pendingIDs[systemID]; existing != nil {
		return fmt.Errorf("%w: duplicate SystemID %q", ErrBindRejected, systemID)
	}
	if uint32(len(s.boundIDs)+len(s.pendingIDs)) >= s.config.maxBoundSessions {
		return fmt.Errorf("%w: maximum bound Sessions reached", ErrBindRejected)
	}
	s.pendingIDs[systemID] = session
	s.sessionIDs[session] = systemID
	return nil
}

// sessionBecameBound commits the previously reserved SystemID only after the
// successful Bind Response has been fully written.
func (s *Server) sessionBecameBound(session *Session) {
	s.mu.Lock()
	systemID := s.sessionIDs[session]
	if s.pendingIDs[systemID] == session {
		delete(s.pendingIDs, systemID)
		s.boundIDs[systemID] = session
	}
	if _, exists := s.preBind[session]; exists {
		delete(s.preBind, session)
		s.releasePendingSocketLocked(s.preBindIP(session))
	}
	s.mu.Unlock()
	if logger := s.config.owner.logger; logger != nil {
		logger.Info("neta: session bound", "system_id", systemID, "remote", addrString(session.RemoteAddr()))
	}
}

// sessionDone removes only entries still owned by this exact Session pointer.
// An old Session can never remove a newer Session using the same SystemID.
func (s *Server) sessionDone(session *Session, cause error) {
	s.mu.Lock()
	systemID := s.sessionIDs[session]
	if logger := s.config.owner.logger; logger != nil {
		// Log while the Session is still registered: Stop waits for every
		// registered Session's Done, so no lifecycle log can be emitted after
		// Stop returns (a user may close the logger right after Stop).
		s.mu.Unlock()
		logger.Info("neta: session closed", "system_id", systemID, "remote", addrString(session.RemoteAddr()), "cause", cause)
		s.mu.Lock()
	}
	delete(s.sessionIDs, session)
	delete(s.sessions, session)
	if _, exists := s.preBind[session]; exists {
		delete(s.preBind, session)
		s.releasePendingSocketLocked(s.preBindIP(session))
	}
	if s.pendingIDs[systemID] == session {
		delete(s.pendingIDs, systemID)
	}
	if s.boundIDs[systemID] == session {
		delete(s.boundIDs, systemID)
	}
	s.mu.Unlock()
}

func addrString(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	return addr.String()
}

// Stop is terminal and idempotent. It closes the listener before taking the
// Session snapshot, closes Pre-Bind Sessions and concurrently Gracefully
// Unbinds every Bound Session. Context expiry forces all remaining Sessions.
func (s *Server) Stop(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	if s.stopDone != nil {
		done := s.stopDone
		s.mu.Unlock()
		select {
		case <-done:
			s.mu.Lock()
			err := s.stopErr
			s.mu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.stopDone = make(chan struct{})
	s.stopping = true
	listener := s.listener
	acceptDone := s.acceptDone
	s.mu.Unlock()

	if listener != nil {
		_ = listener.Close()
	}
	if acceptDone != nil {
		<-acceptDone
	}

	s.mu.Lock()
	sessions := make([]*Session, 0, len(s.sessions))
	for session := range s.sessions {
		sessions = append(sessions, session)
	}
	s.mu.Unlock()

	var wg sync.WaitGroup
	for _, session := range sessions {
		wg.Add(1)
		go func(session *Session) {
			defer wg.Done()
			switch session.State() {
			case SessionStateBound, SessionStateUnbinding:
				_ = session.Unbind(ctx)
			default:
				session.Close()
			}
			<-session.Done()
		}(session)
	}

	allDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(allDone)
	}()

	var stopErr error
	select {
	case <-allDone:
	case <-ctx.Done():
		stopErr = ctx.Err()
		for _, session := range sessions {
			session.Close()
		}
		<-allDone
	}

	s.mu.Lock()
	s.stopErr = stopErr
	close(s.stopDone)
	s.mu.Unlock()
	return stopErr
}
