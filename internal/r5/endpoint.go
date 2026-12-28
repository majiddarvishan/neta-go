package r5

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"
)

var errEndpointStopped = errors.New("r5: endpoint stopped")

// NewClientEndpoint constructs one independent Client per configured session.
// Dial and Bind are deferred until Ready; no request is retried or rerouted.
func NewClientEndpoint(cfg EndpointConfig) (Endpoint, error) {
	if err := validateEndpointConfig(cfg, false); err != nil {
		return nil, err
	}
	if cfg.Implementation == "candidate" {
		return newCandidateEndpoint(cfg, false)
	}
	return newReferenceEndpoint(cfg, false)
}

// NewServerEndpoint starts a TCP listener immediately, making Address usable
// before Ready. Ready waits for all the exact expected identities to be usable.
func NewServerEndpoint(cfg EndpointConfig) (Endpoint, error) {
	if err := validateEndpointConfig(cfg, true); err != nil {
		return nil, err
	}
	if cfg.Implementation == "candidate" {
		return newCandidateEndpoint(cfg, true)
	}
	return newReferenceEndpoint(cfg, true)
}

func validateEndpointConfig(cfg EndpointConfig, server bool) error {
	if cfg.Implementation != "candidate" && cfg.Implementation != "reference" {
		return fmt.Errorf("r5: unknown implementation %q", cfg.Implementation)
	}
	if cfg.Mode != "P" && cfg.Mode != "M" && cfg.Mode != "T" {
		return fmt.Errorf("r5: unknown mode %q", cfg.Mode)
	}
	if cfg.Mode == "T" && cfg.Implementation != "candidate" {
		return errors.New("r5: mode T requires candidate WithMaxResponseBytes; reference has no equivalent")
	}
	if cfg.Sessions < 1 || cfg.Sessions > 100 {
		return errors.New("r5: sessions must be in 1..100")
	}
	_, port, err := net.SplitHostPort(cfg.Address)
	if err != nil {
		return fmt.Errorf("r5: TCP address: %w", err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 || !server && n == 0 {
		return errors.New("r5: invalid TCP port")
	}
	if cfg.Hooks.Request == nil {
		return errors.New("r5: Request hook is required")
	}
	return nil
}

func endpointContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// endpointState contains only tool lifecycle/identity bookkeeping. Hooks are
// invoked directly, with no tool-side callback queue or timestamping delay.
// A peer may claim each expected identity only once: this tool does not support
// reconnect/rebinding, including an external peer attempting to replace itself.
// This also permits the reference's SystemID-only Close hook to identify the
// exact admitted connection without pretending it exposes a public ID.
type endpointState struct {
	cfg       EndpointConfig
	ids       []string
	mu        sync.Mutex
	claimed   map[string]bool
	stopped   chan struct{}
	stopOnce  sync.Once
	readyGate chan struct{}
	connected bool // protected by readyGate
}

func newEndpointState(cfg EndpointConfig) *endpointState {
	s := &endpointState{cfg: cfg, ids: make([]string, cfg.Sessions), claimed: make(map[string]bool, cfg.Sessions), stopped: make(chan struct{}), readyGate: make(chan struct{}, 1)}
	for i := range s.ids {
		s.ids[i] = fmt.Sprintf("r5-%03d", i)
		s.claimed[s.ids[i]] = false
	}
	s.readyGate <- struct{}{}
	return s
}

func (s *endpointState) claim(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	claimed, expected := s.claimed[id]
	if !expected || claimed {
		return fmt.Errorf("r5: unexpected or repeated Bind identity %q", id)
	}
	s.claimed[id] = true
	return nil
}

func (s *endpointState) session(index uint32) (string, error) {
	if uint64(index) >= uint64(len(s.ids)) {
		return "", fmt.Errorf("r5: session index %d out of range", index)
	}
	select {
	case <-s.stopped:
		return "", errEndpointStopped
	default:
		return s.ids[index], nil
	}
}

// Capture handler entry before resolving connection metadata or taking the
// reference identity lock. The parent's clock owns timestamp semantics.
func endpointRequestEntry(hooks Hooks) Stamp {
	if hooks.Now != nil {
		return hooks.Now()
	}
	return Stamp{}
}

func endpointRequest(hooks Hooks, entry Stamp, meta Meta, payload []byte, reply func([]byte) error) {
	if hooks.RequestAt != nil {
		hooks.RequestAt(entry, meta, payload, reply)
		return
	}
	hooks.Request(meta, payload, reply)
}

func (s *endpointState) close(meta Meta, err error) {
	if s.cfg.Hooks.Close != nil {
		s.cfg.Hooks.Close(meta, err)
	}
}

func (s *endpointState) markStopped() { s.stopOnce.Do(func() { close(s.stopped) }) }

func (s *endpointState) ready(ctx context.Context, connect func(context.Context) error, usable func() bool) error {
	ctx = endpointContext(ctx)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.stopped:
		return errEndpointStopped
	case <-s.readyGate:
	}
	defer func() { s.readyGate <- struct{}{} }()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.connected {
		if err := connect(ctx); err != nil {
			// A socket deadline can fire just before the context timer publishes
			// Done. Preserve the transport diagnostic and the readiness deadline.
			if ctx.Err() != nil {
				return errors.Join(err, ctx.Err())
			}
			if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
				return errors.Join(err, context.DeadlineExceeded)
			}
			return err
		}
		s.connected = true
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		select {
		case <-s.stopped:
			return errEndpointStopped
		default:
		}
		if usable() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.stopped:
			return errEndpointStopped
		case <-ticker.C:
		}
	}
}

// Readiness/constructor failure is terminal. Cleanup has independent bounded
// contexts: an expired readiness context must not prevent socket teardown, and
// Stop never inherits an arbitrary user callback's lifetime.
func cleanupEndpoint(e Endpoint) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	stopErr := e.Stop(ctx)
	cancel()
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	waitErr := e.WaitCallbacks(ctx)
	cancel()
	return errors.Join(stopErr, waitErr)
}

func endpointReady(e Endpoint, run func() error) error {
	if err := run(); err != nil {
		return errors.Join(err, cleanupEndpoint(e))
	}
	return nil
}

// callOwners initiates cleanup for every owner, even if ctx is already expired.
// Fan-out is bounded by the validated maximum of 100 independent Clients.
func callOwners(ctx context.Context, calls []func(context.Context) error) error {
	ctx = endpointContext(ctx)
	errs := make([]error, len(calls))
	var wg sync.WaitGroup
	for i, call := range calls {
		wg.Add(1)
		go func(i int, call func(context.Context) error) {
			defer wg.Done()
			errs[i] = call(ctx)
		}(i, call)
	}
	wg.Wait()
	return errors.Join(errs...)
}
