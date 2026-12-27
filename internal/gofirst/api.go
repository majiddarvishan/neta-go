package gofirst

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

type ProtocolVersion = protocolVersion

type BindType = connectionBindMode

const (
	ProtocolV1         = version1
	ProtocolV2         = version2
	BindBiDirectional  = connectionBiDirectional
	BindUniDirectional = connectionUniDirectional
)

type ConnectionID = connectionID

type Status uint8

const (
	StatusOK     Status = 0
	StatusFailed Status = 0xff
	StatusBusy   Status = 0xfe
)

var (
	ErrInvalidConfig       = errInvalidConfig
	ErrCapacity            = errCapacity
	ErrClosed              = errClosed
	ErrStopped             = errStopped
	ErrProtocol            = errProtocol
	ErrInvalidArgument     = errors.New("neta: invalid argument")
	ErrNotConnected        = errors.New("neta: not connected")
	ErrConnectionChanged   = errors.New("neta: connection changed")
	ErrStopping            = errors.New("neta: stopping")
	ErrReconnectInProgress = errors.New("neta: reconnect in progress")
	ErrRequestTimeout      = errors.New("neta: request timeout")
	ErrWriteTimeout        = errors.New("neta: write timeout")
	ErrResponseTooLarge    = errors.New("neta: response too large")
	ErrInvalidToken        = errors.New("neta: invalid response token")
	ErrInternal            = errors.New("neta: internal error")
)

type SendState uint8

const (
	NotSent SendState = iota
	Unknown
)

type RequestError struct {
	SendState SendState
	Cause     error
}

func (e *RequestError) Error() string {
	return fmt.Sprintf("neta: request (%d): %v", e.SendState, e.Cause)
}
func (e *RequestError) Unwrap() error { return e.Cause }

type ErrorScope uint8

const (
	ScopeConnection ErrorScope = iota
	ScopeOwner
)

type InternalError struct {
	Cause        error
	Stack        []byte
	Scope        ErrorScope
	ConnectionID *ConnectionID
}

type BindInfo struct {
	SystemID, RemoteAddr string
	Version              ProtocolVersion
	BindType             BindType
}

type ConnectionInfo struct {
	ID               ConnectionID
	LocalAddr, State string
	Peer             BindInfo
}

func publicBind(info bindInfo) BindInfo {
	direction := BindBiDirectional
	if info.BindType == wire.BindUniDirectional {
		direction = BindUniDirectional
	}
	return BindInfo{info.SystemID, info.RemoteAddr, info.Version, direction}
}

func publicInfo(info connectionInfo) ConnectionInfo {
	return ConnectionInfo{info.ID, info.LocalAddr, info.State, publicBind(info.Peer)}
}

type Response struct {
	ConnectionID ConnectionID
	Sequence     uint32
	Status       Status
	Payload      []byte
}

type Completion func(Response, error)

type IncomingRequest struct {
	Conn     Connection
	Sequence uint32
	Payload  []byte
	Reply    func([]byte, Status) error
	token    ResponseToken
}

func (r IncomingRequest) ResponseToken() ResponseToken { return r.token }

type ownerIdentity struct{ marker byte }

type replyCredit struct{ consumed atomic.Bool }

type ResponseToken struct {
	conn     connection
	owner    *ownerIdentity
	sequence uint32
	credit   *replyCredit
}

type RequestOption struct{ max int }

func WithMaxResponseBytes(n int) RequestOption { return RequestOption{n} }

type Handlers struct {
	OnBound         func(Connection)
	OnRequest       func(IncomingRequest)
	OnClose         func(ConnectionInfo, error)
	OnInternalError func(InternalError)
}

type ClientConfig struct {
	Address, SystemID           string
	Version                     ProtocolVersion
	BindType                    BindType
	DialContext                 func(context.Context, string, string) (net.Conn, error)
	ConnectTimeout, BindTimeout *time.Duration
	BusyAgreed                  bool
	Reconnect                   ReconnectConfig
	Session                     SessionConfig
	OwnerLimits                 OwnerLimits
	Workers                     WorkerConfig
	Handlers                    Handlers
}

type ServerConfig struct {
	ListenAddress        string
	Listener             net.Listener
	Versions             []ProtocolVersion
	ValidateBind         func(context.Context, BindInfo) error
	BusyPeers            map[string]bool
	BindTimeout          *time.Duration
	MaxPreBind, MaxBound int
	Session              SessionConfig
	OwnerLimits          OwnerLimits
	Workers              WorkerConfig
	Handlers             Handlers
}

type Client struct{ owner *connectionClient }
type Server struct{ owner *connectionServer }
type Connection struct{ conn connection }

func privateHandlers(h Handlers) connectionHandlers {
	result := connectionHandlers{}
	if h.OnBound != nil {
		result.onBound = func(c connection) { h.OnBound(Connection{c}) }
	}
	if h.OnClose != nil {
		result.onClose = func(i connectionInfo, err error) { h.OnClose(publicInfo(i), err) }
	}
	return result
}

func NewClient(cfg ClientConfig) (*Client, error) {
	if cfg.BindType == BindBiDirectional && cfg.Handlers.OnRequest == nil || cfg.BindType == BindUniDirectional && cfg.Handlers.OnRequest != nil {
		return nil, fmt.Errorf("%w: Handlers.OnRequest and BindType", ErrInvalidConfig)
	}
	owner, err := newConnectionClient(connectionClientConfig{
		Address: cfg.Address, SystemID: cfg.SystemID, Version: cfg.Version, BindType: cfg.BindType,
		DialContext: cfg.DialContext, ConnectTimeout: cfg.ConnectTimeout, BindTimeout: cfg.BindTimeout,
		BusyAgreed: cfg.BusyAgreed, Reconnect: cfg.Reconnect, Session: cfg.Session,
		OwnerLimits: cfg.OwnerLimits, Workers: cfg.Workers, Handlers: privateHandlers(cfg.Handlers),
	})
	if err != nil {
		return nil, err
	}
	owner.connector.owner.messages = newMessageOwner(owner.settings, cfg.Handlers, false)
	owner.connector.owner.messages.client = owner
	return &Client{owner}, nil
}

func NewServer(cfg ServerConfig) (*Server, error) {
	if cfg.Handlers.OnRequest == nil {
		return nil, fmt.Errorf("%w: Handlers.OnRequest", ErrInvalidConfig)
	}
	var validate func(context.Context, bindInfo) error
	if cfg.ValidateBind != nil {
		validate = func(ctx context.Context, info bindInfo) error { return cfg.ValidateBind(ctx, publicBind(info)) }
	}
	owner, err := newConnectionServer(connectionServerConfig{
		ListenAddress: cfg.ListenAddress, Listener: cfg.Listener, Versions: cfg.Versions,
		ValidateBind: validate, BusyPeers: cfg.BusyPeers, BindTimeout: cfg.BindTimeout,
		MaxPreBind: cfg.MaxPreBind, MaxBound: cfg.MaxBound, Session: cfg.Session,
		OwnerLimits: cfg.OwnerLimits, Workers: cfg.Workers, Handlers: privateHandlers(cfg.Handlers),
	})
	if err != nil {
		return nil, err
	}
	owner.owner.messages = newMessageOwner(owner.settings, cfg.Handlers, true)
	return &Server{owner}, nil
}

func (c *Client) Connect(ctx context.Context) error { return c.owner.connect(ctx) }
func (s *Server) Start() error                      { return s.owner.start() }
func (s *Server) Addr() net.Addr                    { return s.owner.addr() }
func (c *Client) Connection() (Connection, bool) {
	v, ok := c.owner.connection()
	return Connection{v}, ok
}
func (s *Server) Connection(id string) (Connection, bool) {
	v, ok := s.owner.connection(id)
	return Connection{v}, ok
}
func (s *Server) Connections() []ConnectionInfo {
	private := s.owner.connections()
	infos := make([]ConnectionInfo, len(private))
	for i, info := range private {
		infos[i] = publicInfo(info)
	}
	return infos
}
func (c Connection) Info() ConnectionInfo             { return publicInfo(c.conn.info()) }
func (c Connection) Close()                           { c.conn.close() }
func (c Connection) Unbind(ctx context.Context) error { return unbindConnection(ctx, c.conn) }
func (c *Client) Stop(ctx context.Context) error {
	return stopMessageOwner(ctx, c.owner.connector.owner, c.owner.shutdown)
}
func (s *Server) Stop(ctx context.Context) error {
	return stopMessageOwner(ctx, s.owner.owner, s.owner.shutdown)
}
func (c *Client) WaitCallbacks(ctx context.Context) error { return c.owner.waitCallbacks(ctx) }
func (s *Server) WaitCallbacks(ctx context.Context) error { return s.owner.waitCallbacks(ctx) }
func (c *Client) Stats() Stats                            { return ownerStats(c.owner.connector.owner) }
func (s *Server) Stats() Stats                            { return ownerStats(s.owner.owner) }
func (c Connection) Stats() Stats                         { return connectionStats(c.conn) }
func (c *Client) Request(ctx context.Context, payload []byte, opts ...RequestOption) (Response, error) {
	v, ok := c.owner.connection()
	if !ok {
		return Response{}, &RequestError{NotSent, ownerSendError(c.owner.connector.owner)}
	}
	return requestOn(ctx, v, payload, nil, false, true, opts...)
}
func (c Connection) Request(ctx context.Context, payload []byte, opts ...RequestOption) (Response, error) {
	return requestOn(ctx, c.conn, payload, nil, false, false, opts...)
}
func (s *Server) Request(ctx context.Context, id string, payload []byte, opts ...RequestOption) (Response, error) {
	v, ok := s.owner.connection(id)
	if !ok {
		return Response{}, &RequestError{NotSent, ownerSendError(s.owner.owner)}
	}
	return requestOn(ctx, v, payload, nil, false, true, opts...)
}
func (c *Client) RequestAsync(ctx context.Context, payload []byte, done Completion, opts ...RequestOption) error {
	v, ok := c.owner.connection()
	if !ok {
		return &RequestError{NotSent, ownerSendError(c.owner.connector.owner)}
	}
	_, err := requestOn(ctx, v, payload, done, true, true, opts...)
	return err
}
func (c Connection) RequestAsync(ctx context.Context, payload []byte, done Completion, opts ...RequestOption) error {
	_, err := requestOn(ctx, c.conn, payload, done, true, false, opts...)
	return err
}
func (s *Server) RequestAsync(ctx context.Context, id string, payload []byte, done Completion, opts ...RequestOption) error {
	v, ok := s.owner.connection(id)
	if !ok {
		return &RequestError{NotSent, ownerSendError(s.owner.owner)}
	}
	_, err := requestOn(ctx, v, payload, done, true, true, opts...)
	return err
}
func (c *Client) SendOneWay(payload []byte) error {
	v, ok := c.owner.connection()
	if !ok {
		return ownerSendError(c.owner.connector.owner)
	}
	return oneWayOn(v, payload, true)
}
func (s *Server) SendOneWay(id string, payload []byte) error {
	v, ok := s.owner.connection(id)
	if !ok {
		return ownerSendError(s.owner.owner)
	}
	return oneWayOn(v, payload, true)
}
func (c Connection) SendOneWay(payload []byte) error { return oneWayOn(c.conn, payload, false) }
func (c *Client) SendResponse(t ResponseToken, payload []byte, status Status) error {
	return respond(c.owner.connector.owner, t, payload, status)
}
func (s *Server) SendResponse(t ResponseToken, payload []byte, status Status) error {
	return respond(s.owner.owner, t, payload, status)
}

type Stats struct {
	SessionQueueFull, OwnerQueueFull, SessionQueueBytesFull, OwnerQueueBytesFull               uint64
	BusySent, BusyDropped, AdmissionRejected, LateResponses, RequestTimeouts, ResponseTooLarge uint64
	ReconnectAttempts                                                                          uint64
	LastCloseCause                                                                             error
	ActiveSessions, PendingBinds                                                               int
	InboundQueueFrames, OutboundQueueFrames, Pending, AsyncSlots                               int
	InboundQueueBytes, OutboundQueueBytes, ResponseBytes, ApplicationBytes                     int64
}
