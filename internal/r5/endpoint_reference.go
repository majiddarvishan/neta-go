package r5

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/majiddarvishan/neta-go/internal/core"
)

type referenceEndpoint struct {
	state   *endpointState
	server  *core.Server
	clients []*core.Client

	identityMu sync.Mutex
	nextID     uint64
	serverIDs  map[string]uint64
	clientIDs  map[*core.Session]uint64
}

func newReferenceEndpoint(cfg EndpointConfig, server bool) (Endpoint, error) {
	e := &referenceEndpoint{state: newEndpointState(cfg), serverIDs: make(map[string]uint64, cfg.Sessions), clientIDs: make(map[*core.Session]uint64, cfg.Sessions)}
	// Busy is a local explicit opt-in in the reference, not a wire negotiation.
	// The server allowlist admits only the peers for which that opt-in is agreed.
	sessionOptions := []core.SessionOption{core.WithProtocolVersion(core.ProtocolVersionV2), core.WithRejectOverloadedRequests()}
	if cfg.Mode == "M" {
		sessionOptions = append(sessionOptions,
			core.WithMaxOutstandingRequestsPerSession(512), core.WithMaxIncomingApplicationFrames(256), core.WithMaxOutgoingApplicationFrames(256),
			core.WithMaxQueuedIncomingBytes(4<<20), core.WithMaxQueuedOutgoingBytes(4<<20),
			core.WithApplicationCallbackConcurrency(1), core.WithCompletionCallbackConcurrency(1), core.WithRequestTimeout(30*time.Second))
	}
	if server {
		options := []core.ServerOption{
			core.WithServerListenAddress(cfg.Address), core.WithServerSessionOptions(sessionOptions...),
			core.WithBindValidator(func(info core.BindInfo) error {
				if info.BindType != uint8(core.BindTypeBiDirectional) {
					return errors.New("r5: bidirectional Bind required")
				}
				return e.state.claim(info.SystemID)
			}),
			core.WithServerOnBoundHandler(func(id string) { e.serverIdentity(id, true) }),
			core.WithServerOnRequestHandler(func(id string, req core.Request) {
				entry := endpointRequestEntry(cfg.Hooks)
				endpointRequest(cfg.Hooks, entry, Meta{Connection: e.serverIdentity(id, true), Sequence: req.Sequence}, req.Payload, func(payload []byte) error {
					return e.server.SendResponse(req, payload, core.StatusOK) // no retry, same origin
				})
			}),
			core.WithServerOnCloseHandler(func(id string, err error, _ core.SessionDiagnostics) {
				e.state.close(Meta{Connection: e.serverIdentity(id, false)}, err)
			}),
		}
		if cfg.Mode == "M" {
			options = append(options, core.WithServerMaxOutstandingRequests(32768))
		}
		s, err := core.NewServer(options...)
		if err != nil {
			return nil, err
		}
		e.server = s
		if err := s.Start(); err != nil {
			return nil, errors.Join(err, cleanupEndpoint(e))
		}
	} else {
		for _, id := range e.state.ids {
			c, err := core.NewClient(
				core.WithClientAddress(cfg.Address), core.WithClientSystemID(id), core.WithClientBindType(core.BindTypeBiDirectional), core.WithAutoReconnect(false), core.WithClientSessionOptions(sessionOptions...),
				core.WithClientOnBoundHandler(func(session *core.Session) { e.clientIdentity(session, true) }),
				core.WithClientOnRequestHandler(func(session *core.Session, req core.Request) {
					entry := endpointRequestEntry(cfg.Hooks)
					endpointRequest(cfg.Hooks, entry, Meta{Connection: e.clientIdentity(session, true), Sequence: req.Sequence}, req.Payload, func(payload []byte) error {
						return session.SendResponse(req.Sequence, payload, core.StatusOK) // no retry
					})
				}),
				core.WithClientOnCloseHandler(func(session *core.Session, err error) {
					e.state.close(Meta{Connection: e.clientIdentity(session, false)}, err)
				}),
			)
			if err != nil {
				return nil, errors.Join(err, cleanupEndpoint(e))
			}
			e.clients = append(e.clients, c)
		}
	}
	return e, nil
}

// IDs are diagnostic, stable only inside this endpoint, and guarded because
// callbacks for different owners/lanes may run concurrently. They are NOT
// public reference ConnectionIDs. The server adapter forbids identity reuse.
func (e *referenceEndpoint) serverIdentity(id string, create bool) uint64 {
	if id == "" {
		return 0 // pre-Bind close: no observed bound identity
	}
	e.identityMu.Lock()
	defer e.identityMu.Unlock()
	if e.serverIDs[id] == 0 && create {
		e.nextID++
		e.serverIDs[id] = e.nextID
	}
	return e.serverIDs[id]
}

func (e *referenceEndpoint) clientIdentity(session *core.Session, create bool) uint64 {
	if session == nil {
		return 0
	}
	e.identityMu.Lock()
	defer e.identityMu.Unlock()
	if e.clientIDs[session] == 0 && create {
		e.nextID++
		e.clientIDs[session] = e.nextID
	}
	return e.clientIDs[session]
}

func (e *referenceEndpoint) Address() string {
	if e.server != nil && e.server.Addr() != nil {
		return e.server.Addr().String()
	}
	return e.state.cfg.Address
}

func (e *referenceEndpoint) Ready(ctx context.Context) error {
	return endpointReady(e, func() error {
		return e.state.ready(ctx, func(ctx context.Context) error {
			for _, client := range e.clients {
				if err := client.Connect(ctx); err != nil {
					return err
				}
			}
			return nil
		}, func() bool {
			for i, id := range e.state.ids {
				if e.server != nil {
					info, ok := e.server.Connection(id)
					if !ok || info.ProtocolVersion != core.ProtocolVersionV2 || e.serverIdentity(id, false) == 0 {
						return false
					}
				} else {
					session, ok := e.clients[i].CurrentSession()
					if !ok || e.clientIdentity(session, false) == 0 {
						return false
					}
				}
			}
			return true
		})
	})
}

func (e *referenceEndpoint) connection(index uint32, id string) Meta {
	if e.server != nil {
		return Meta{Connection: e.serverIdentity(id, false)}
	}
	session, _ := e.clients[index].CurrentSession()
	return Meta{Connection: e.clientIdentity(session, false)}
}

func (e *referenceEndpoint) Async(ctx context.Context, index uint32, payload []byte, done func(Reply)) (Meta, error) {
	ctx = endpointContext(ctx)
	if err := ctx.Err(); err != nil {
		return Meta{}, err
	}
	if done == nil {
		return Meta{}, errors.New("r5: nil completion")
	}
	id, err := e.state.session(index)
	if err != nil {
		return Meta{}, err
	}
	meta := e.connection(index, id)
	connectionID := meta.Connection
	completion := func(response core.Response, err error) {
		entry := endpointRequestEntry(e.state.cfg.Hooks)
		r := referenceReply(connectionID, response, err)
		r.Entry = entry
		done(r)
	}
	meta.Call = endpointRequestEntry(e.state.cfg.Hooks)
	if e.server != nil {
		meta.Sequence, err = e.server.SendRequest(id, payload, completion)
	} else {
		meta.Sequence, err = e.clients[index].SendRequest(payload, completion)
	}
	// Unlike candidate RequestAsync, the reference public Async send has no ctx
	// parameter. Cancellation is checked before invoking it, not emulated with
	// extra timers/callbacks after admission. Its configured timeout still runs.
	return meta, err
}

func (e *referenceEndpoint) Sync(ctx context.Context, index uint32, payload []byte) (Reply, error) {
	ctx = endpointContext(ctx)
	if err := ctx.Err(); err != nil {
		return Reply{Result: ResultReject}, err
	}
	id, err := e.state.session(index)
	if err != nil {
		return Reply{Result: ResultReject}, err
	}
	meta := e.connection(index, id)
	var response core.Response
	meta.Call = endpointRequestEntry(e.state.cfg.Hooks)
	if e.server != nil {
		response, err = e.server.Request(ctx, id, payload)
	} else {
		response, err = e.clients[index].Request(ctx, payload)
	}
	returned := endpointRequestEntry(e.state.cfg.Hooks)
	reply := referenceReply(meta.Connection, response, err)
	reply.Meta.Call = meta.Call
	reply.Entry = returned
	// These errors are exclusive to pre-admission paths. ErrClosed and context
	// cancellation may occur after admission and must NOT be called rejection.
	if errors.Is(err, core.ErrNotBound) || errors.Is(err, core.ErrUnknownConnection) || errors.Is(err, core.ErrQueueFull) || errors.Is(err, core.ErrFrameTooLarge) {
		reply.Result = ResultReject
	}
	return reply, err
}

func referenceReply(connection uint64, response core.Response, err error) Reply {
	reply := Reply{Meta: Meta{Connection: connection, Sequence: response.Sequence}, Payload: response.Payload, Result: ResultOK}
	switch {
	case errors.Is(err, core.ErrRequestTimeout), errors.Is(err, context.DeadlineExceeded):
		reply.Result = ResultTimeout
	case err != nil:
		reply.Result = ResultError
	case response.Status == core.StatusBusy:
		reply.Result = ResultBusy
	case response.Status != core.StatusOK:
		reply.Result = ResultStatus
	}
	return reply
}

func (e *referenceEndpoint) Stop(ctx context.Context) error {
	e.state.markStopped()
	if e.server != nil {
		return e.server.Stop(endpointContext(ctx))
	}
	calls := make([]func(context.Context) error, len(e.clients))
	for i, client := range e.clients {
		calls[i] = client.Stop
	}
	return callOwners(ctx, calls)
}

func (e *referenceEndpoint) WaitCallbacks(ctx context.Context) error {
	if e.server != nil {
		return e.server.WaitCallbacks(endpointContext(ctx))
	}
	calls := make([]func(context.Context) error, len(e.clients))
	for i, client := range e.clients {
		calls[i] = client.WaitCallbacks
	}
	return callOwners(ctx, calls)
}

func (e *referenceEndpoint) resolvedSettings() map[string]any {
	pending := 128
	if e.state.cfg.Mode == "M" {
		pending = 512
	}
	return map[string]any{
		"source":                           "adapter-resolved defaults from internal/core/config.go and explicit options; no public effective-config getter; worker ceilings are observable in Stats",
		"runtime_configuration_observable": false,
		"session": map[string]any{
			"pending": pending, "inbound_queue_frames": 256, "outbound_queue_frames": 256, "inbound_queue_bytes": 4 << 20, "outbound_queue_bytes": 4 << 20,
			"application_concurrency": 1, "completion_concurrency": 1, "request_timeout_ns": int64(30 * time.Second), "write_timeout_ns": int64(30 * time.Second),
			"frame_assembly_timeout_ns": int64(30 * time.Second), "enquire_idle_ns": int64(30 * time.Second), "enquire_timeout_ns": int64(10 * time.Second), "unbind_timeout_ns": int64(10 * time.Second),
			"control_bytes": 4 << 10, "retained_application_bytes": 16 << 20, "retained_completion_bytes": 16 << 20,
			"callback_panic_ring_capacity": 8, "callback_panic_byte_budget": 256 << 10, "reject_overloaded_requests": true,
		},
		"owner": map[string]any{
			"pending": 32768, "retained_application_bytes": 512 << 20, "retained_completion_bytes": 256 << 20, "close_event_credits": 1024,
			"server_aggregate_queue_frames": 65536, "server_aggregate_queue_bytes": 256 << 20, "server_queue_budget_shared_between_directions": true,
			"worker_idle_grace_ns": int64(30 * time.Second),
		},
		"connect_timeout_ns": int64(30 * time.Second), "bind_timeout_ns": int64(30 * time.Second), "max_pre_bind": 128, "max_pre_bind_per_ip": 0, "max_bound": 1024, "reconnect": false,
	}
}

func (e *referenceEndpoint) Snapshot() any {
	stats := make([]core.ClientStats, 0, len(e.clients))
	sessionStats := make([]core.SessionStats, 0, len(e.clients))
	identities := make(map[string]uint64, len(e.state.ids))
	var serverStats any
	var connections []core.ConnectionInfo
	if e.server != nil {
		serverStats = e.server.Stats()
		connections = e.server.Connections()
		for _, id := range e.state.ids {
			identities[id] = e.serverIdentity(id, false)
		}
	} else {
		for i, client := range e.clients {
			stats = append(stats, client.Stats())
			if session, ok := client.CurrentSession(); ok {
				sessionStats = append(sessionStats, session.Stats())
				identities[e.state.ids[i]] = e.clientIdentity(session, false)
			}
		}
	}
	return map[string]any{
		"implementation": "reference", "mode": e.state.cfg.Mode, "server": e.server != nil, "address": e.Address(),
		"system_ids": append([]string(nil), e.state.ids...), "protocol": "V2", "bind": "bidirectional", "busy_agreed": true,
		"rebind_allowed": false, "automatic_retry": false, "configuration": e.resolvedSettings(),
		"client_stats": stats, "session_stats": sessionStats, "server_stats": serverStats, "connections": connections, "diagnostic_connection_ids": identities,
		"connection_identity":        "stable endpoint-local diagnostic uint64 assigned once per observed bound connection; NOT a public ConnectionID",
		"async_context":              "checked before SendRequest; public reference Async has no post-admission context cancellation",
		"unavailable_configuration":  []string{"per-request max response bytes", "response reservation byte budget (retained completion bytes have different semantics)", "separate owner directional queue budgets", "AsyncSlots", "BusySlots", "BusyBurst", "owner ControlBytes"},
		"unavailable_stats":          []string{"candidate ResponseBytes", "candidate AsyncSlots", "candidate AdmissionRejected", "candidate LateResponses", "candidate RequestTimeouts", "candidate ResponseTooLarge", "candidate OnInternalError"},
		"server_protocol_limitation": "reference public server cannot restrict accepted versions; Ready verifies all expected connections use V2",
	}
}

var _ Endpoint = (*referenceEndpoint)(nil)
