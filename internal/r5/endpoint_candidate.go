package r5

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"time"

	neta "github.com/majiddarvishan/neta-go"
)

// EndpointInternalError is delivered through Hooks.Close as a diagnostic event,
// NOT a lifecycle Close. It must not be silently discarded or counted as a
// second connection close. The candidate's ordinary OnClose is still delivered.
// Meta.Connection is zero for an owner-scoped report without a connection ID.
type EndpointInternalError struct{ Report neta.InternalError }

func (e *EndpointInternalError) Error() string {
	return fmt.Sprintf("r5: candidate OnInternalError (not a lifecycle close): %v", e.Report.Cause)
}
func (e *EndpointInternalError) Unwrap() error { return e.Report.Cause }

type candidateEndpoint struct {
	state          *endpointState
	server         *neta.Server
	clients        []*neta.Client
	processors     int
	internalErrors atomic.Uint64
}

func newCandidateEndpoint(cfg EndpointConfig, server bool) (Endpoint, error) {
	e := &candidateEndpoint{state: newEndpointState(cfg), processors: runtime.GOMAXPROCS(0)}
	handlers := neta.Handlers{
		OnRequest: func(req neta.IncomingRequest) {
			entry := endpointRequestEntry(cfg.Hooks)
			endpointRequest(cfg.Hooks, entry, Meta{Connection: uint64(req.Conn.Info().ID), Sequence: req.Sequence}, req.Payload, func(payload []byte) error {
				return req.Reply(payload, neta.StatusOK) // exactly one attempt; no retry
			})
		},
		OnClose: func(info neta.ConnectionInfo, err error) {
			e.state.close(Meta{Connection: uint64(info.ID)}, err)
		},
		OnInternalError: func(report neta.InternalError) {
			e.internalErrors.Add(1)
			meta := Meta{}
			if report.ConnectionID != nil {
				meta.Connection = uint64(*report.ConnectionID)
			}
			e.state.close(meta, &EndpointInternalError{Report: report})
		},
	}
	var session neta.SessionConfig
	var owner neta.OwnerLimits
	if cfg.Mode != "P" {
		timeout := 30 * time.Second
		session = neta.SessionConfig{Pending: 512, InboundQueueFrames: 256, OutboundQueueFrames: 256, InboundQueueBytes: 4 << 20, OutboundQueueBytes: 4 << 20, ApplicationConcurrency: 1, CompletionConcurrency: 1, RequestTimeout: &timeout}
		if server {
			owner.Pending = 32768
		}
	}
	if server {
		peers := make(map[string]bool, len(e.state.ids))
		for _, id := range e.state.ids {
			peers[id] = true
		}
		s, err := neta.NewServer(neta.ServerConfig{
			ListenAddress: cfg.Address, Versions: []neta.ProtocolVersion{neta.ProtocolV2}, BusyPeers: peers,
			ValidateBind: func(ctx context.Context, info neta.BindInfo) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				if info.BindType != neta.BindBiDirectional || info.Version != neta.ProtocolV2 {
					return errors.New("r5: V2 bidirectional Bind required")
				}
				return e.state.claim(info.SystemID)
			},
			Session: session, OwnerLimits: owner, Handlers: handlers,
		})
		if err != nil {
			return nil, err
		}
		e.server = s
		if err := s.Start(); err != nil {
			return nil, errors.Join(err, cleanupEndpoint(e))
		}
	} else {
		for _, id := range e.state.ids {
			c, err := neta.NewClient(neta.ClientConfig{Address: cfg.Address, SystemID: id, Version: neta.ProtocolV2, BindType: neta.BindBiDirectional, BusyAgreed: true, Reconnect: neta.ReconnectConfig{Enabled: false}, Session: session, Handlers: handlers})
			if err != nil {
				return nil, errors.Join(err, cleanupEndpoint(e))
			}
			e.clients = append(e.clients, c)
		}
	}
	return e, nil
}

func (e *candidateEndpoint) Address() string {
	if e.server != nil && e.server.Addr() != nil {
		return e.server.Addr().String()
	}
	return e.state.cfg.Address
}

func (e *candidateEndpoint) Ready(ctx context.Context) error {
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
				var ok bool
				if e.server != nil {
					_, ok = e.server.Connection(id)
				} else {
					_, ok = e.clients[i].Connection()
				}
				if !ok {
					return false
				}
			}
			return true
		})
	})
}

func (e *candidateEndpoint) options() []neta.RequestOption {
	if e.state.cfg.Mode == "T" {
		return []neta.RequestOption{neta.WithMaxResponseBytes(PayloadSize)}
	}
	return nil
}

func (e *candidateEndpoint) connection(index uint32, id string) Meta {
	var conn neta.Connection
	var ok bool
	if e.server != nil {
		conn, ok = e.server.Connection(id)
	} else {
		conn, ok = e.clients[index].Connection()
	}
	if ok {
		return Meta{Connection: uint64(conn.Info().ID)}
	}
	return Meta{}
}

func (e *candidateEndpoint) Async(ctx context.Context, index uint32, payload []byte, done func(Reply)) (Meta, error) {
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
	completion := func(response neta.Response, err error) {
		entry := endpointRequestEntry(e.state.cfg.Hooks)
		r := candidateReply(response, err)
		r.Entry = entry
		done(r)
	}
	opts := e.options()
	meta.Call = endpointRequestEntry(e.state.cfg.Hooks)
	if e.server != nil {
		err = e.server.RequestAsync(ctx, id, payload, completion, opts...)
	} else {
		err = e.clients[index].RequestAsync(ctx, payload, completion, opts...)
	}
	// RequestAsync exposes no sequence at API return. Zero is explicitly unknown,
	// not an invented sequence; the completion carries the real sequence/ID.
	return meta, err
}

func (e *candidateEndpoint) Sync(ctx context.Context, index uint32, payload []byte) (Reply, error) {
	ctx = endpointContext(ctx)
	if err := ctx.Err(); err != nil {
		return Reply{Result: ResultReject}, err
	}
	id, err := e.state.session(index)
	if err != nil {
		return Reply{Result: ResultReject}, err
	}
	var response neta.Response
	opts := e.options()
	call := endpointRequestEntry(e.state.cfg.Hooks)
	if e.server != nil {
		response, err = e.server.Request(ctx, id, payload, opts...)
	} else {
		response, err = e.clients[index].Request(ctx, payload, opts...)
	}
	returned := endpointRequestEntry(e.state.cfg.Hooks)
	// NotSent describes wire-write state, not API admission: an accepted,
	// queued request can time out before its writer starts. Preserve terminal
	// timeout/error taxonomy rather than inventing a direct rejection here.
	reply := candidateReply(response, err)
	reply.Meta.Call = call
	reply.Entry = returned
	return reply, err
}

func candidateReply(response neta.Response, err error) Reply {
	reply := Reply{Meta: Meta{Connection: uint64(response.ConnectionID), Sequence: response.Sequence}, Payload: response.Payload, Result: ResultOK}
	switch {
	case errors.Is(err, neta.ErrRequestTimeout), errors.Is(err, context.DeadlineExceeded):
		reply.Result = ResultTimeout
	case err != nil:
		reply.Result = ResultError
	case response.Status == neta.StatusBusy:
		reply.Result = ResultBusy
	case response.Status != neta.StatusOK:
		reply.Result = ResultStatus
	}
	return reply
}

func (e *candidateEndpoint) Stop(ctx context.Context) error {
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

func (e *candidateEndpoint) WaitCallbacks(ctx context.Context) error {
	if e.server != nil {
		return e.server.WaitCallbacks(endpointContext(ctx))
	}
	calls := make([]func(context.Context) error, len(e.clients))
	for i, client := range e.clients {
		calls[i] = client.WaitCallbacks
	}
	return callOwners(ctx, calls)
}

func durationPointer(value time.Duration) *time.Duration { return &value }

// No effective-config getter is exposed by the candidate public API. These
// resolved values mirror the inspected internal/gofirst defaults, not runtime
// introspection; Snapshot explicitly labels that provenance. They are never
// fed back into a P constructor to change its defaults.
func (e *candidateEndpoint) resolvedSettings() map[string]any {
	session := neta.SessionConfig{
		RequestTimeout: durationPointer(30 * time.Second), WriteTimeout: durationPointer(30 * time.Second), FrameAssemblyTimeout: durationPointer(30 * time.Second),
		EnquireIdle: durationPointer(30 * time.Second), EnquireTimeout: durationPointer(10 * time.Second), UnbindTimeout: durationPointer(10 * time.Second),
		InboundQueueFrames: 256, OutboundQueueFrames: 256, InboundQueueBytes: 4 << 20, OutboundQueueBytes: 4 << 20,
		Pending: 512, AsyncSlots: 512, BusySlots: 64, BusyBurst: 4, ResponseBytes: 64 << 20, ApplicationBytes: 16 << 20, ControlBytes: 4 << 10,
		ApplicationConcurrency: 1, CompletionConcurrency: 1,
	}
	owner := neta.OwnerLimits{InboundQueueFrames: 65536, OutboundQueueFrames: 65536, InboundQueueBytes: 256 << 20, OutboundQueueBytes: 256 << 20, Pending: 32768, AsyncSlots: 32768, BusySlots: 4096, CloseSlots: 1024, ResponseBytes: 512 << 20, ApplicationBytes: 512 << 20, ControlBytes: 4 << 20}
	return map[string]any{
		"source":                           "adapter-resolved defaults from internal/gofirst/settings.go and bind_config.go; no public effective-config getter",
		"runtime_configuration_observable": false,
		"session":                          session, "owner_limits": owner,
		"workers":            neta.WorkerConfig{Application: 2 * e.processors, Completion: e.processors, Lifecycle: 2, IdleTimeout: durationPointer(30 * time.Second)},
		"connect_timeout_ns": int64(30 * time.Second), "bind_timeout_ns": int64(30 * time.Second),
		"max_pre_bind": 128, "max_bound": 1024,
		"reconnect": neta.ReconnectConfig{Enabled: false, InitialDelay: durationPointer(time.Second), MaxDelay: durationPointer(30 * time.Second)},
	}
}

func (e *candidateEndpoint) Snapshot() any {
	stats := make([]neta.Stats, 0, len(e.clients))
	connections := make([]neta.ConnectionInfo, 0, len(e.state.ids))
	if e.server != nil {
		stats = append(stats, e.server.Stats())
		connections = e.server.Connections()
	} else {
		for _, client := range e.clients {
			stats = append(stats, client.Stats())
			if connection, ok := client.Connection(); ok {
				connections = append(connections, connection.Info())
			}
		}
	}
	maxResponse := any(nil)
	resolvedMaxResponse := (1 << 20) - 10
	if e.state.cfg.Mode == "T" {
		maxResponse = PayloadSize
		resolvedMaxResponse = PayloadSize
	}
	return map[string]any{
		"implementation": "candidate", "mode": e.state.cfg.Mode, "server": e.server != nil, "address": e.Address(),
		"system_ids": append([]string(nil), e.state.ids...), "protocol": "V2", "bind": "bidirectional", "busy_agreed": true,
		"rebind_allowed": false, "automatic_retry": false, "max_response_bytes_option": maxResponse,
		"source_resolved_max_response_bytes": resolvedMaxResponse, "source_resolved_response_reservation_bytes": resolvedMaxResponse + 10,
		"configuration": e.resolvedSettings(), "stats": stats, "connections": connections,
		"connection_identity": "public process-local neta.ConnectionID", "async_sequence_at_return": "not exposed; zero means unknown",
		"internal_error_reports": e.internalErrors.Load(), "internal_error_hook": "Hooks.Close receives *EndpointInternalError; not a lifecycle close",
		"unavailable_stats": []string{"worker counts are not exposed by candidate Stats"},
	}
}

var _ Endpoint = (*candidateEndpoint)(nil)
