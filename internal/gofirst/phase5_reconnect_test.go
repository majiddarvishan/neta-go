package gofirst

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func TestPhase5ReconnectCausePolicy(t *testing.T) {
	cases := []struct {
		name  string
		cause error
		want  bool
	}{
		{"tcp-eof", io.EOF, true}, {"transient-network", io.ErrUnexpectedEOF, true}, {"write-timeout", ErrWriteTimeout, true}, {"enquire-timeout", ErrRequestTimeout, true},
		{"close", ErrClosed, false}, {"unbind", fmt.Errorf("peer: %w", ErrClosed), false}, {"stop", ErrStopped, false}, {"stopping", ErrStopping, false}, {"bind-rejected", errBindRejected, false}, {"duplicate-bind", errDuplicate, false}, {"protocol", ErrProtocol, false}, {"configuration", ErrInvalidConfig, false}, {"internal", ErrInternal, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := phase5NewClock()
			r := phase5New(t, "client", phase5Config{reconnect: ReconnectConfig{Enabled: true}, timing: clock.timing()})
			peer, conn := r.open(t, "first")
			e, err := selectedEntry(conn.conn, false)
			if err != nil {
				t.Fatal(err)
			}
			// Supply a classified primary transport cause at its normal finalization
			// boundary. Separate pipe/deadline/interop suites exercise its generation.
			e.finish(fmt.Errorf("primary: %w", tc.cause))
			_ = peer.Close()
			phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.readers == 0 && r.registry.writers == 0 && r.registry.timers == 0 })
			if !errors.Is(conn.Stats().LastCloseCause, tc.cause) {
				t.Fatal("primary cause replaced")
			}
			if tc.want {
				tick := phase2Receive(t, clock.ticks)
				if tick.delay <= 0 || tick.delay > time.Second {
					t.Fatalf("initial delay: %s", tick.delay)
				}
				r.registry.mu.Lock()
				count := r.registry.reconnects
				r.registry.mu.Unlock()
				if count != 1 {
					t.Fatal("recovery ownership not singular")
				}
			} else {
				r.registry.mu.Lock()
				count := r.registry.reconnects
				r.registry.mu.Unlock()
				if count != 0 || clock.waits.Load() != 0 {
					t.Fatal("terminal cause scheduled recovery")
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.stop(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func phase5ManualConnectRejected(t *testing.T, r *phase5Rig) {
	t.Helper()
	for i := 0; i < 4; i++ {
		ctx := context.Background()
		if i%2 == 1 {
			ctx = phase5Canceled()
		}
		done := make(chan error, 1)
		go func() { done <- r.client.Connect(ctx) }()
		if err := phase2Receive(t, done); !errors.Is(err, ErrReconnectInProgress) {
			t.Fatalf("manual connect joined recovery: %v", err)
		}
	}
}

func TestPhase5ReconnectStagesManualAndStop(t *testing.T) {
	for _, stage := range []string{"wait", "dial", "bind", "bind-reject", "bind-protocol"} {
		t.Run(stage, func(t *testing.T) {
			clock := phase5NewClock()
			r := phase5New(t, "client", phase5Config{reconnect: ReconnectConfig{Enabled: true}, timing: clock.timing()})
			peer, _ := r.open(t, "initial")
			_ = peer.Close()
			tick := phase2Receive(t, clock.ticks)
			phase5ManualConnectRejected(t, r)
			if stage != "wait" {
				close(tick.release)
				phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.dials == 1 })
				phase5ManualConnectRejected(t, r)
			}
			if stage == "bind" || stage == "bind-reject" || stage == "bind-protocol" {
				socket, remote := net.Pipe()
				defer remote.Close()
				_ = remote.SetDeadline(time.Now().Add(5 * time.Second))
				r.dials <- socket
				frame, err := readBind(remote, wire.CommandBindRequest)
				if err != nil {
					t.Fatal(err)
				}
				phase5ManualConnectRejected(t, r)
				if stage != "bind" {
					response, _ := wire.EncodeBindResponseV2(frame.Header.Sequence, wire.StatusFailed, wire.Bind{Type: wire.BindBiDirectional})
					if stage == "bind-protocol" {
						response, _ = wire.EncodeEnquireLinkResponse(frame.Header.Sequence)
					}
					phase3InboundWrite(t, remote, response)
					phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.reconnects == 0 })
					phase5NoValue(t, clock.ticks)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.stop(ctx); err != nil {
				t.Fatal(err)
			}
			if err := r.wait(ctx); err != nil {
				t.Fatal(err)
			}
			if got := r.stats(); got.ReconnectAttempts > 1 || got.ActiveSessions != 0 || got.PendingBinds != 0 {
				t.Fatalf("recovery survived Stop: %+v", got)
			}
			if clock.waits.Load() != 1 {
				t.Fatal("manual connect or terminal failure changed schedule")
			}
			phase5NoValue(t, r.bound)
		})
	}
}

func phase5RecordedDelays(t *testing.T, cfg ReconnectConfig, n int) []time.Duration {
	t.Helper()
	clock := phase5NewClock()
	r := phase5New(t, "client", phase5Config{reconnect: cfg, timing: clock.timing()})
	// Each failed Dial is a real connector attempt after the initial live Bind.
	peer, _ := r.open(t, "delay-baseline")
	var attempts atomic.Int32
	r.client.owner.connector.config.dialContext = func(context.Context, string, string) (net.Conn, error) { attempts.Add(1); return nil, io.EOF }
	_ = peer.Close()
	delays := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		tick := phase2Receive(t, clock.ticks)
		delays = append(delays, tick.delay)
		close(tick.release)
	}
	// Stop cancels the next virtual timer; exactly one failed attempt per release.
	phase2AwaitRegistry(t, r.registry, func() bool { return r.statsLockedAttempts() >= uint64(n) })
	r.shutdown()
	return delays
}
func (r *phase5Rig) statsLockedAttempts() uint64 { return r.registry.messages.used.ReconnectAttempts }

func TestPhase5ReconnectDefaultsCapsAndCopies(t *testing.T) {
	duration := func(d time.Duration) *time.Duration { return &d }
	cases := []struct {
		name      string
		cfg       ReconnectConfig
		base, max time.Duration
	}{
		{"omitted", ReconnectConfig{Enabled: true}, time.Second, 30 * time.Second},
		{"explicit", ReconnectConfig{Enabled: true, InitialDelay: duration(time.Second), MaxDelay: duration(30 * time.Second)}, time.Second, 30 * time.Second},
		{"base-only", ReconnectConfig{Enabled: true, InitialDelay: duration(2 * time.Second)}, 2 * time.Second, 30 * time.Second},
		{"cap-only", ReconnectConfig{Enabled: true, MaxDelay: duration(10 * time.Second)}, time.Second, 10 * time.Second},
		{"equal", ReconnectConfig{Enabled: true, InitialDelay: duration(500 * time.Millisecond), MaxDelay: duration(500 * time.Millisecond)}, 500 * time.Millisecond, 500 * time.Millisecond},
	}
	var baseline []time.Duration
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := phase5RecordedDelays(t, tc.cfg, 10)
			base := tc.base
			for i, d := range got {
				want := base - 1
				if base == 1 {
					want = 0
				}
				if d != want || d > tc.max {
					t.Fatalf("delay[%d]=%s, base=%s cap=%s", i, d, base, tc.max)
				}
				if base > tc.max/2 {
					base = tc.max
				} else {
					base *= 2
				}
			}
			if tc.name == "omitted" {
				baseline = got
			}
			if tc.name == "explicit" {
				for i, d := range got {
					if d != baseline[i] {
						t.Fatal("default schedule differs")
					}
				}
			}
		})
	}
	// Two independent supervisors capture settings at construction. Mutating the
	// caller's pointers afterwards changes neither schedule nor the other owner.
	base, max := 2*time.Second, 10*time.Second
	clocks := []*phase5Clock{phase5NewClock(), phase5NewClock()}
	first := phase5New(t, "client", phase5Config{reconnect: ReconnectConfig{Enabled: true, InitialDelay: &base, MaxDelay: &max}, timing: clocks[0].timing()})
	base, max = 3*time.Second, 15*time.Second
	second := phase5New(t, "client", phase5Config{reconnect: ReconnectConfig{Enabled: true, InitialDelay: &base, MaxDelay: &max}, timing: clocks[1].timing()})
	base, max = 0, 0
	rigs := []*phase5Rig{first, second}
	caps := []time.Duration{10 * time.Second, 15 * time.Second}
	bases := []time.Duration{2 * time.Second, 3 * time.Second}
	for _, r := range rigs {
		peer, _ := r.open(t, "copy")
		r.client.owner.connector.config.dialContext = func(context.Context, string, string) (net.Conn, error) { return nil, io.EOF }
		_ = peer.Close()
	}
	for i := 0; i < 7; i++ {
		for j, c := range clocks {
			tick := phase2Receive(t, c.ticks)
			if tick.delay != bases[j]-1 || tick.delay > caps[j] {
				t.Fatalf("owner%d schedule changed: %s", j, tick.delay)
			}
			close(tick.release)
			if bases[j] > caps[j]/2 {
				bases[j] = caps[j]
			} else {
				bases[j] *= 2
			}
		}
	}
	first.shutdown()
	tick := phase2Receive(t, clocks[1].ticks)
	close(tick.release)
	if second.stats().ReconnectAttempts < 7 {
		t.Fatal("stopping first canceled second")
	}
}

func TestPhase5ReconnectConfigurationMatrix(t *testing.T) {
	d := func(v time.Duration) *time.Duration { return &v }
	cases := []struct {
		name      string
		base, max *time.Duration
		valid     bool
	}{
		{"none", nil, nil, true}, {"base-too-large", d(2 * time.Second), d(time.Second), false}, {"cap-only-too-small", nil, d(500 * time.Millisecond), false}, {"base-only-too-large", d(31 * time.Second), nil, false},
		{"equal", d(500 * time.Millisecond), d(500 * time.Millisecond), true}, {"smaller", d(250 * time.Millisecond), d(500 * time.Millisecond), true},
		{"zero-base", d(0), d(10 * time.Second), false}, {"zero-cap", d(2 * time.Second), d(0), false}, {"both-zero", d(0), d(0), false},
	}
	for _, v := range []time.Duration{-1, -time.Second} {
		cases = append(cases, struct {
			name      string
			base, max *time.Duration
			valid     bool
		}{fmt.Sprintf("negative-base-%d", v), d(v), d(10 * time.Second), false}, struct {
			name      string
			base, max *time.Duration
			valid     bool
		}{fmt.Sprintf("negative-cap-%d", v), d(2 * time.Second), d(v), false}, struct {
			name      string
			base, max *time.Duration
			valid     bool
		}{fmt.Sprintf("both-negative-%d", v), d(v), d(v), false})
	}
	for _, enabled := range []bool{false, true} {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("enabled=%t/%s", enabled, tc.name), func(t *testing.T) {
				var dials atomic.Int32
				client, err := NewClient(ClientConfig{Address: "pipe:1", SystemID: "validation", Reconnect: ReconnectConfig{Enabled: enabled, InitialDelay: tc.base, MaxDelay: tc.max}, DialContext: func(context.Context, string, string) (net.Conn, error) { dials.Add(1); return nil, io.EOF }, Handlers: Handlers{OnRequest: func(IncomingRequest) {}}})
				if (err == nil) != tc.valid || dials.Load() != 0 {
					t.Fatalf("validation or constructor IO: %v dials=%d", err, dials.Load())
				}
				if client != nil {
					client.owner.shutdown()
				}
				// Omitting invalid explicit values restores independent defaults.
				if !tc.valid {
					base, cap := tc.base, tc.max
					if base != nil && *base <= 0 {
						base = nil
					}
					if cap != nil && *cap <= 0 {
						cap = nil
					}
					if tc.name == "base-too-large" || tc.name == "base-only-too-large" || tc.name == "cap-only-too-small" {
						return
					}
					fresh, err := NewClient(ClientConfig{Address: "pipe:1", SystemID: "omitted", BindType: BindUniDirectional, Reconnect: ReconnectConfig{Enabled: enabled, InitialDelay: base, MaxDelay: cap}})
					if err != nil {
						t.Fatalf("omitted invalid values still rejected: %v", err)
					}
					fresh.owner.shutdown()
				}
			})
		}
	}
	for _, cfg := range []ReconnectConfig{{}, {Enabled: false}, {InitialDelay: d(500 * time.Millisecond), MaxDelay: d(500 * time.Millisecond)}} {
		clock := phase5NewClock()
		r := phase5New(t, "client", phase5Config{reconnect: cfg, timing: clock.timing()})
		peer, _ := r.open(t, "disabled")
		_ = peer.Close()
		phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.active == 0 && r.registry.readers == 0 })
		if clock.waits.Load() != 0 {
			t.Fatal("disabled scheduling was activated by times")
		}
	}
}

func TestPhase5ReconnectJitterAndOverflow(t *testing.T) {
	for _, maximum := range []time.Duration{5 * time.Millisecond, time.Duration(1<<63 - 1)} {
		t.Run(fmt.Sprintf("cap=%d", maximum), func(t *testing.T) {
			base := time.Millisecond
			if maximum > time.Hour {
				base = maximum/2 + 1
			}
			clock := phase5NewClock()
			timing := clock.timing()
			var sequence atomic.Int32
			timing.jitter = func(n int64) int64 {
				switch sequence.Add(1) % 3 {
				case 0:
					return n - 1
				case 1:
					return 0
				default:
					return n / 2
				}
			}
			r := phase5New(t, "client", phase5Config{reconnect: ReconnectConfig{Enabled: true, InitialDelay: &base, MaxDelay: &maximum}, timing: timing})
			peer, _ := r.open(t, "jitter")
			r.client.owner.connector.config.dialContext = func(context.Context, string, string) (net.Conn, error) { return nil, io.EOF }
			_ = peer.Close()
			current := base
			for i := 0; i < 12; i++ {
				tick := phase2Receive(t, clock.ticks)
				if tick.delay < current/2 || tick.delay >= current || tick.delay > maximum {
					t.Fatalf("jitter/overflow: delay=%s base=%s cap=%s", tick.delay, current, maximum)
				}
				close(tick.release)
				if current > maximum/2 {
					current = maximum
				} else {
					current *= 2
				}
			}
		})
	}
}

// Transport-owned timestamps keep Dial and Bind work separate from the
// supervisor's injected wait. These are local correctness observations, not
// latency measurements or a performance qualification.
type phase5BindTimingConn struct {
	net.Conn
	mu      sync.Mutex
	start   time.Time
	elapsed chan time.Duration
}

func (c *phase5BindTimingConn) SetDeadline(deadline time.Time) error {
	err := c.Conn.SetDeadline(deadline)
	if err == nil {
		c.mu.Lock()
		if !deadline.IsZero() {
			c.start = time.Now()
		} else if !c.start.IsZero() {
			c.elapsed <- time.Since(c.start)
			c.start = time.Time{}
		}
		c.mu.Unlock()
	}
	return err
}
func TestPhase5ReconnectAttemptWorkSeparateFromWait(t *testing.T) {
	clock := phase5NewClock()
	r := phase5New(t, "client", phase5Config{reconnect: ReconnectConfig{Enabled: true}, timing: clock.timing()})
	peer, _ := r.open(t, "timed-initial")
	dialEntered, releaseDial := make(chan struct{}), make(chan struct{})
	dialDuration, bindDuration := make(chan time.Duration, 1), make(chan time.Duration, 1)
	socket, remote := net.Pipe()
	defer remote.Close()
	r.client.owner.connector.config.dialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		started := time.Now()
		close(dialEntered)
		select {
		case <-releaseDial:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		dialDuration <- time.Since(started)
		return &phase5BindTimingConn{Conn: socket, elapsed: bindDuration}, nil
	}
	_ = peer.Close()
	tick := phase2Receive(t, clock.ticks)
	close(tick.release)
	phase2Receive(t, dialEntered)
	phase5ManualConnectRejected(t, r)
	close(releaseDial)
	frame, err := readBind(remote, wire.CommandBindRequest)
	if err != nil {
		t.Fatal(err)
	}
	phase5ManualConnectRejected(t, r)
	response, _ := wire.EncodeBindResponseV2(frame.Header.Sequence, wire.StatusOK, wire.Bind{Type: wire.BindBiDirectional})
	phase3InboundWrite(t, remote, response)
	conn := phase2Receive(t, r.bound)
	dial, bind := phase2Receive(t, dialDuration), phase2Receive(t, bindDuration)
	if dial <= 0 || bind <= 0 {
		t.Fatal("attempt timing boundaries missing")
	}
	t.Logf("separate local observations: wait=%s Dial=%s Bind=%s; cap applies to wait only", tick.delay, dial, bind)
	phase5Roundtrip(t, conn, remote)
	_ = remote.Close()
	next := phase2Receive(t, clock.ticks)
	if next.delay != tick.delay {
		t.Fatal("attempt work changed/reset delay incorrectly")
	}
}
