package main

import (
	"context"
	"errors"
	"fmt"
	"sort"

	neta "github.com/majiddarvishan/neta-go"
)

// peerRegistry maps configured peers and routes to Bind SystemIDs. Liveness is
// read from the Server itself, so a late OnClose of an old connection can never
// hide a newer one. It is never a durable message queue.
type peerRegistry struct {
	server     *neta.Server // set once before Start
	bindToPeer map[string]string
	peerToBind map[string]string
	routes     map[string]string
	inflight   chan struct{}
}

var (
	errUnknownRoute = errors.New("route is not configured")
	errPeerOffline  = errors.New("target peer has no bound session")
	errDispatchBusy = errors.New("demo dispatch capacity exhausted")
)

type peerSnapshot struct {
	PeerID   string
	SystemID string
	Online   bool
}

func newPeerRegistry(cfg demoConfig) *peerRegistry {
	r := &peerRegistry{
		bindToPeer: make(map[string]string, len(cfg.Peers)),
		routes:     make(map[string]string, len(cfg.Routes)),
		peerToBind: make(map[string]string, len(cfg.Peers)),
		inflight:   make(chan struct{}, cfg.MaxInflight),
	}
	for _, peer := range cfg.Peers {
		r.bindToPeer[peer.BindSystemID] = peer.ID
		r.peerToBind[peer.ID] = peer.BindSystemID
	}
	for key, peerID := range cfg.Routes {
		r.routes[key] = peerID
	}
	return r
}

func (r *peerRegistry) validateBind(info neta.BindInfo) error {
	if info.BindType != neta.BindBiDirectional {
		return fmt.Errorf("internal peer link requires a bidirectional neta Bind")
	}
	if _, known := r.bindToPeer[info.SystemID]; !known {
		return fmt.Errorf("unknown internal peer Bind identity")
	}
	// This is a configured allowlist, NOT cryptographic authentication.
	// Production needs the application application HELLO, role and epoch validation.
	return nil
}

func (r *peerRegistry) online(systemID string) bool {
	conn, ok := r.server.Connection(systemID)
	return ok && conn.Info().State == "bound"
}

func (r *peerRegistry) lookup(routeKey string) (string, string, error) {
	peerID, known := r.routes[routeKey]
	if !known {
		return "", "", fmt.Errorf("%w: %q", errUnknownRoute, routeKey)
	}
	systemID := r.peerToBind[peerID]
	if !r.online(systemID) {
		return peerID, "", fmt.Errorf("%w: %s", errPeerOffline, peerID)
	}
	return peerID, systemID, nil
}

// dispatch locally admits exactly one Request to exactly one configured peer.
// Never replay on an ambiguous result, disconnect or reconnect.
func (r *peerRegistry) dispatch(ctx context.Context, routeKey string, payload []byte, completion neta.Completion) (string, error) {
	if completion == nil {
		return "", errors.New("completion must not be nil")
	}
	peerID, systemID, err := r.lookup(routeKey)
	if err != nil {
		return peerID, err
	}
	select {
	case r.inflight <- struct{}{}:
	default:
		return peerID, errDispatchBusy
	}
	err = r.server.RequestAsync(ctx, systemID, payload, func(resp neta.Response, completionErr error) {
		defer func() { <-r.inflight }()
		completion(resp, completionErr)
	})
	if err != nil {
		<-r.inflight
		return peerID, err
	}
	return peerID, nil
}

func (r *peerRegistry) peers() []peerSnapshot {
	out := make([]peerSnapshot, 0, len(r.bindToPeer))
	for bindID, peerID := range r.bindToPeer {
		out = append(out, peerSnapshot{PeerID: peerID, SystemID: bindID, Online: r.online(bindID)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PeerID < out[j].PeerID })
	return out
}
