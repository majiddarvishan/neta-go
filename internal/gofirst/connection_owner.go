package gofirst

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

type connectionBindMode uint8

const (
	connectionBiDirectional connectionBindMode = iota
	connectionUniDirectional
)

type connectionHandlers struct {
	onBound func(connection)
	onClose func(connectionInfo, error)
}

type connectionClientConfig struct {
	Address, SystemID           string
	Version                     protocolVersion
	BindType                    connectionBindMode
	DialContext                 func(context.Context, string, string) (net.Conn, error)
	ConnectTimeout, BindTimeout *time.Duration
	BusyAgreed                  bool
	Reconnect                   ReconnectConfig
	Session                     SessionConfig
	OwnerLimits                 OwnerLimits
	Workers                     WorkerConfig
	Handlers                    connectionHandlers
}

type connectionServerConfig struct {
	ListenAddress string
	Listener      net.Listener
	Versions      []protocolVersion
	ValidateBind  func(context.Context, bindInfo) error
	BusyPeers     map[string]bool
	BindTimeout   *time.Duration
	MaxPreBind    int
	MaxBound      int
	Session       SessionConfig
	OwnerLimits   OwnerLimits
	Workers       WorkerConfig
	Handlers      connectionHandlers
}

type connectionClient struct {
	connector connector
	settings  runtimeSettings
}

func newConnectionClient(cfg connectionClientConfig) (*connectionClient, error) {
	settings, err := normalizeSettings(cfg.Session, cfg.OwnerLimits, cfg.Workers, cfg.Reconnect)
	if err != nil {
		return nil, err
	}
	direction := wire.BindBiDirectional
	switch cfg.BindType {
	case connectionBiDirectional:
	case connectionUniDirectional:
		direction = wire.BindUniDirectional
	default:
		return nil, fmt.Errorf("%w: BindType", errInvalidConfig)
	}
	binding, err := newClientBindConfig(cfg.Address, cfg.SystemID, cfg.Version, direction, cfg.BusyAgreed, cfg.ConnectTimeout, cfg.BindTimeout, cfg.DialContext)
	if err != nil {
		return nil, err
	}
	r, err := newConfiguredBindRegistry(bindLimits{maxPreBind: 1, maxBound: 1, closeSlots: settings.owner.CloseSlots}, settings, cfg.Handlers.onBound, cfg.Handlers.onClose)
	if err != nil {
		return nil, err
	}
	return &connectionClient{connector: connector{owner: r, config: binding}, settings: settings}, nil
}

func (c *connectionClient) connect(ctx context.Context) error {
	r := c.connector.owner
	r.mu.Lock()
	recovering := r.messages != nil && r.messages.reconnecting
	r.mu.Unlock()
	if recovering {
		return ErrReconnectInProgress
	}
	conn, err := c.connector.connect(ctx)
	if err != nil {
		return err
	}
	startBoundControls(conn, c.settings.session)
	return nil
}

func (c *connectionClient) connection() (connection, bool) {
	r := c.connector.owner
	r.mu.Lock()
	var entry *bindEntry
	for _, current := range r.entries {
		entry = current
		break
	}
	r.mu.Unlock()
	if entry == nil {
		return connection{}, false
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if !entry.published || entry.closed {
		return connection{}, false
	}
	return connection{entry.handle}, true
}

func (c *connectionClient) shutdown() { c.connector.owner.stop() }

func (c *connectionClient) waitCallbacks(ctx context.Context) error {
	return c.connector.owner.waitQuiescent(ctx)
}

type ownedListener struct {
	net.Listener
	once sync.Once
	err  error
}

func (l *ownedListener) Close() error {
	l.once.Do(func() { l.err = l.Listener.Close() })
	return l.err
}

type connectionServer struct {
	mu       sync.Mutex
	owner    *bindRegistry
	settings runtimeSettings
	binding  serverBindConfig
	address  string
	listener *ownedListener
	starting bool
	started  bool
	serveErr error
}

func newConnectionServer(cfg connectionServerConfig) (*connectionServer, error) {
	if (cfg.ListenAddress == "") == (cfg.Listener == nil) {
		return nil, fmt.Errorf("%w: exactly one of ListenAddress or Listener is required", errInvalidConfig)
	}
	settings, err := normalizeSettings(cfg.Session, cfg.OwnerLimits, cfg.Workers, ReconnectConfig{})
	if err != nil {
		return nil, err
	}
	binding, err := newServerBindConfig(cfg.Versions, cfg.BusyPeers, cfg.BindTimeout, cfg.ValidateBind)
	if err != nil {
		return nil, err
	}
	r, err := newConfiguredBindRegistry(bindLimits{maxPreBind: cfg.MaxPreBind, maxBound: cfg.MaxBound, closeSlots: settings.owner.CloseSlots}, settings, cfg.Handlers.onBound, cfg.Handlers.onClose)
	if err != nil {
		return nil, err
	}
	server := &connectionServer{owner: r, settings: settings, binding: binding, address: cfg.ListenAddress}
	if cfg.Listener != nil {
		server.listener = &ownedListener{Listener: cfg.Listener}
	}
	return server, nil
}

func (s *connectionServer) start() error {
	s.mu.Lock()
	if s.starting || s.started {
		s.mu.Unlock()
		return errConnecting
	}
	s.owner.mu.Lock()
	if s.owner.stopped || s.owner.stopping {
		s.owner.mu.Unlock()
		s.mu.Unlock()
		return errStopped
	}
	s.owner.setups++
	s.owner.mu.Unlock()
	s.starting = true
	listener := s.listener
	s.mu.Unlock()
	releaseSetup := func() {
		s.owner.mu.Lock()
		s.owner.setups--
		s.owner.signalLocked()
		s.owner.mu.Unlock()
	}
	if listener == nil {
		socket, err := net.Listen("tcp", s.address)
		if err != nil {
			s.mu.Lock()
			s.starting = false
			s.mu.Unlock()
			releaseSetup()
			return err
		}
		listener = &ownedListener{Listener: socket}
	}
	s.mu.Lock()
	s.owner.mu.Lock()
	stopped := s.owner.stopped || s.owner.stopping
	if !stopped {
		s.listener = listener
		s.started = true
	}
	s.starting = false
	s.owner.mu.Unlock()
	s.mu.Unlock()
	if stopped {
		_ = listener.Close()
		releaseSetup()
		return errStopped
	}
	go func() {
		defer releaseSetup()
		err := runAccept(s.owner, listener, s.binding, func(conn connection) { startBoundControls(conn, s.settings.session) })
		s.mu.Lock()
		s.serveErr = err
		s.mu.Unlock()
	}()
	return nil
}

func (s *connectionServer) addr() net.Addr {
	s.mu.Lock()
	listener := s.listener
	s.mu.Unlock()
	if listener == nil {
		return nil
	}
	return listener.Addr()
}

func (s *connectionServer) connection(systemID string) (connection, bool) {
	return s.owner.connection(systemID)
}

func (s *connectionServer) connections() []connectionInfo {
	s.owner.mu.Lock()
	entries := make([]*bindEntry, 0, len(s.owner.entries))
	for _, entry := range s.owner.entries {
		entries = append(entries, entry)
	}
	s.owner.mu.Unlock()
	infos := make([]connectionInfo, 0, len(entries))
	for _, entry := range entries {
		entry.mu.Lock()
		if entry.published && !entry.closed {
			infos = append(infos, entry.info)
		}
		entry.mu.Unlock()
	}
	return infos
}

func (s *connectionServer) shutdown() {
	s.owner.mu.Lock()
	s.owner.setups++
	s.owner.mu.Unlock()
	defer func() {
		s.owner.mu.Lock()
		s.owner.setups--
		s.owner.signalLocked()
		s.owner.mu.Unlock()
	}()
	s.owner.stop()
	s.mu.Lock()
	listener := s.listener
	s.mu.Unlock()
	if listener != nil {
		_ = listener.Close()
	}
}

func (s *connectionServer) waitCallbacks(ctx context.Context) error {
	return s.owner.waitQuiescent(ctx)
}
