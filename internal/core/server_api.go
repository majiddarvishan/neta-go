package core

import (
	"context"
	"net"
)

// ServerBoundHandler is called after an accepted connection completed Bind.
// systemID is the identity the peer presented and the key for every
// Server send method.
type ServerBoundHandler func(systemID string)

// ServerRequestHandler handles an inbound Application Request. Answer it with
// Server.SendResponse(req, payload, status), either before returning or later
// from any goroutine.
type ServerRequestHandler func(systemID string, req Request)

// ServerCloseHandler is called after a connection has fully closed. systemID
// is empty when the connection closed before completing Bind. diagnostics is
// the connection's final callback-panic snapshot; it is no longer available
// from the Server once the connection has closed.
type ServerCloseHandler func(systemID string, cause error, diagnostics SessionDiagnostics)

// ConnectionInfo is a read-only snapshot of one Bound connection.
type ConnectionInfo struct {
	SystemID        string
	RemoteAddr      net.Addr
	State           SessionState
	ProtocolVersion ProtocolVersion
	Stats           SessionStats
}

func connectionInfo(session *Session) ConnectionInfo {
	return ConnectionInfo{
		SystemID:        session.SystemID(),
		RemoteAddr:      session.RemoteAddr(),
		State:           session.State(),
		ProtocolVersion: session.ProtocolVersion(),
		Stats:           session.Stats(),
	}
}

func (s *Server) connectionFor(systemID string) (*Session, error) {
	session, ok := s.boundSession(systemID)
	if !ok {
		return nil, ErrUnknownConnection
	}
	return session, nil
}

// ConnectionRef identifies exactly one Server connection. It is comparable,
// local to this process and not a SystemID, network identity or wire token.
type ConnectionRef struct{ origin *Session }

// Connection returns the source connection of a Server request, or the zero
// reference for a Client request. Retain the reference, not the request payload.
func (r Request) Connection() ConnectionRef { return ConnectionRef{origin: r.origin} }

// Bound reports whether the connection is still live. It is not a reservation.
func (c ConnectionRef) Bound() bool {
	return c.origin != nil && c.origin.State() == SessionStateBound
}

// SendRequest targets the same connection even if its SystemID has since rebound.
func (c ConnectionRef) SendRequest(payload []byte, completion CompletionHandler) (uint32, error) {
	if c.origin == nil {
		return 0, ErrUnknownConnection
	}
	return c.origin.SendRequest(payload, completion)
}

// Close closes only the referenced connection. The zero reference is a no-op.
func (c ConnectionRef) Close() {
	if c.origin != nil {
		c.origin.Close()
	}
}

// SendRequest sends a Request to the Bound connection identified by systemID.
// Like Client.SendRequest, success confirms local queue admission only; the
// terminal result is delivered to completion. It returns ErrUnknownConnection
// if no Bound connection has that system ID.
func (s *Server) SendRequest(systemID string, payload []byte, completion CompletionHandler) (uint32, error) {
	session, err := s.connectionFor(systemID)
	if err != nil {
		return 0, err
	}
	return session.SendRequest(payload, completion)
}

// SendRequestOwned is SendRequest without copying payload: ownership of the
// payload backing array transfers to the Server on success.
func (s *Server) SendRequestOwned(systemID string, payload []byte, completion CompletionHandler) (uint32, error) {
	session, err := s.connectionFor(systemID)
	if err != nil {
		return 0, err
	}
	return session.SendRequestOwned(payload, completion)
}

// SendNoWait sends a one-way message to the Bound connection identified by
// systemID. Success confirms local queue admission only.
func (s *Server) SendNoWait(systemID string, payload []byte) (uint32, error) {
	session, err := s.connectionFor(systemID)
	if err != nil {
		return 0, err
	}
	return session.SendNoWait(payload)
}

// SendNoWaitOwned is SendNoWait without copying payload: ownership of the
// payload backing array transfers to the Server on success.
func (s *Server) SendNoWaitOwned(systemID string, payload []byte) (uint32, error) {
	session, err := s.connectionFor(systemID)
	if err != nil {
		return 0, err
	}
	return session.SendNoWaitOwned(payload)
}

// Request sends a Request to the Bound connection identified by systemID and
// waits for its Response, ctx cancellation or the request timeout.
func (s *Server) Request(ctx context.Context, systemID string, payload []byte) (Response, error) {
	session, err := s.connectionFor(systemID)
	if err != nil {
		return Response{}, err
	}
	return session.Request(ctx, payload)
}

// SendResponse answers req on the exact connection that delivered it. If that
// connection has closed it returns its close error (for example ErrClosed);
// the Response is never sent to a newer connection with the same system ID.
// It returns ErrForeignRequest for a Request that this Server's request
// handler did not deliver.
func (s *Server) SendResponse(req Request, payload []byte, status uint8) error {
	origin := req.origin
	if s == nil || origin == nil {
		return ErrForeignRequest
	}
	s.mu.Lock()
	_, owned := s.sessions[origin]
	s.mu.Unlock()
	if !owned {
		if err := origin.Err(); err != nil {
			return err
		}
		return ErrForeignRequest
	}
	return origin.SendResponse(req.Sequence, payload, status)
}

// CloseConnection forcibly closes the Bound connection identified by systemID.
func (s *Server) CloseConnection(systemID string) error {
	session, err := s.connectionFor(systemID)
	if err != nil {
		return err
	}
	session.Close()
	return nil
}

// UnbindConnection gracefully unbinds the Bound connection identified by
// systemID and waits for the peer's Unbind Response or ctx.
func (s *Server) UnbindConnection(ctx context.Context, systemID string) error {
	session, err := s.connectionFor(systemID)
	if err != nil {
		return err
	}
	return session.Unbind(ctx)
}

// Connection returns a snapshot of the Bound connection identified by systemID.
func (s *Server) Connection(systemID string) (ConnectionInfo, bool) {
	session, ok := s.boundSession(systemID)
	if !ok {
		return ConnectionInfo{}, false
	}
	return connectionInfo(session), true
}

// Connections returns snapshots of all currently Bound connections in no
// particular order. A connection may close at any time after the snapshot.
func (s *Server) Connections() []ConnectionInfo {
	sessions := s.boundSessions()
	infos := make([]ConnectionInfo, 0, len(sessions))
	for _, session := range sessions {
		infos = append(infos, connectionInfo(session))
	}
	return infos
}

// ConnectionDiagnostics returns the callback-panic diagnostics of the Bound
// connection identified by systemID.
func (s *Server) ConnectionDiagnostics(systemID string) (SessionDiagnostics, bool) {
	session, ok := s.boundSession(systemID)
	if !ok {
		return SessionDiagnostics{}, false
	}
	return session.Diagnostics(), true
}
