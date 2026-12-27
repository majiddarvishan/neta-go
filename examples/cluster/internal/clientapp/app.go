// Package clientapp is the cluster client fleet: many Clients, each connected
// to one of several servers. You choose which Clients send (config "senders"
// or the console), and every Client also answers Requests its server sends.
package clientapp

import (
	"bufio"
	"context"
	_ "embed"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/majiddarvishan/goconfig"
	"github.com/majiddarvishan/neta-go"
	"github.com/majiddarvishan/neta-go/examples/cluster/internal/common"
	"github.com/majiddarvishan/neta-go/examples/cluster/internal/serverapp"
)

//go:embed schema.json
var Schema string

type member struct {
	name    string
	server  string
	address string
	client  *neta.Client
	metrics common.Metrics
	served  atomic.Uint64 // Requests from the server answered by this Client
}

// App is the running client fleet.
type App struct {
	config         *goconfig.Manager
	log            common.Logger
	closeLog       func()
	interval       time.Duration
	connectTimeout time.Duration
	members        map[string]*member
	order          []string
	rate           atomic.Int64 // live value of /load/rate (Requests/s per sender)

	loads sync.WaitGroup
}

// New builds the fleet from a goconfig Manager (see config/clients.json).
func New(config *goconfig.Manager) (*App, error) {
	root := config.Config()
	name := common.Str(root, "name", "cluster-clients")
	appLog, libLog, closeLog, err := common.BuildLogger(common.ReadLoggerConfig(common.Child(root, "logger")), name)
	if err != nil {
		return nil, err
	}
	a := &App{config: config, log: appLog, closeLog: closeLog, members: map[string]*member{}}
	fail := func(err error) (*App, error) { closeLog(); return nil, err }
	if a.interval, err = common.Interval(root); err != nil {
		return fail(err)
	}
	clientCfg := common.Child(root, "client")
	if a.connectTimeout, err = common.Duration(clientCfg, "connect_timeout", 5*time.Second); err != nil {
		return fail(err)
	}
	sessionOptions, err := common.SessionSettings(common.Child(clientCfg, "session"))
	if err != nil {
		return fail(err)
	}

	addresses := map[string]string{}
	servers, _ := common.Child(root, "servers").GetArray()
	for _, s := range servers {
		addresses[common.Str(s, "name", "")] = common.Str(s, "address", "")
	}
	clients, _ := common.Child(root, "clients").GetArray()
	for _, c := range clients {
		m := &member{name: common.Str(c, "system_id", ""), server: common.Str(c, "server", "")}
		if _, dup := a.members[m.name]; dup {
			return fail(fmt.Errorf("clients: duplicate system_id %q", m.name))
		}
		if m.address = addresses[m.server]; m.address == "" {
			return fail(fmt.Errorf("client %s: unknown server %q", m.name, m.server))
		}
		settings := neta.ClientConfig{
			Address: m.address, SystemID: m.name, BindType: neta.BindBiDirectional,
			ConnectTimeout: &a.connectTimeout,
			Reconnect:      neta.ReconnectConfig{Enabled: common.Bool(clientCfg, "auto_reconnect", true)},
			Workers:        common.Workers(common.Child(clientCfg, "workers")), Session: sessionOptions,
			OwnerLimits: neta.OwnerLimits{Pending: common.Int(clientCfg, "max_outstanding_requests", 0)},
			Handlers: neta.Handlers{OnRequest: func(req neta.IncomingRequest) {
				err := common.SendWithRetry(func() error { return req.Reply(req.Payload, neta.StatusOK) }, time.Second)
				if err == nil {
					m.served.Add(1)
				}
			}},
		}
		if libLog != nil {
			settings.Handlers.OnBound = func(conn neta.Connection) {
				libLog.Info("transport bound", "client", m.name, "connection_id", uint64(conn.Info().ID))
			}
			settings.Handlers.OnClose = func(info neta.ConnectionInfo, cause error) {
				libLog.Info("transport closed", "client", m.name, "connection_id", uint64(info.ID), "cause", cause)
			}
			settings.Handlers.OnInternalError = func(e neta.InternalError) {
				libLog.Error("transport internal error", "client", m.name, "scope", e.Scope, "cause", e.Cause, "stack", string(e.Stack))
			}
		}
		if m.client, err = neta.NewClient(settings); err != nil {
			return fail(fmt.Errorf("client %s: %w", m.name, err))
		}
		a.members[m.name] = m
		a.order = append(a.order, m.name)
	}
	sort.Strings(a.order)

	// /load/rate can be changed while the program runs (console "rate N"):
	// goconfig validates the new value against the schema, then the senders
	// pick it up on their next message.
	load := common.Child(root, "load")
	a.rate.Store(int64(common.Int(load, "rate", 0)))
	if rateNode := common.Child(load, "rate"); rateNode != nil {
		if err := config.OnReplace(rateNode, func(*goconfig.Node) error { return nil }); err != nil {
			return fail(err)
		}
		if err := config.OnReplaceCommitted(rateNode, func(n *goconfig.Node) {
			v, _ := n.GetInt()
			a.rate.Store(int64(v))
			a.log.Info("load rate changed", "rate_per_sender", v)
		}); err != nil {
			return fail(err)
		}
	}
	return a, nil
}

// Start connects every Client. With auto-reconnect a Client whose server is
// not up yet keeps retrying in the background.
func (a *App) Start(ctx context.Context) {
	var wg sync.WaitGroup
	for _, name := range a.order {
		m := a.members[name]
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, a.connectTimeout)
			defer cancel()
			if err := m.client.Connect(cctx); err != nil {
				a.log.Warn("connect failed (auto-reconnect keeps trying if enabled)", "client", m.name, "server", m.server, "err", err)
				return
			}
			a.log.Info("connected", "client", m.name, "server", m.server, "addr", m.address)
		}()
	}
	wg.Wait()
}

// Metrics returns the metrics of one Client (nil if unknown).
func (a *App) Metrics(name string) *common.Metrics {
	if m := a.members[name]; m != nil {
		return &m.metrics
	}
	return nil
}

// Served is how many server Requests the Client answered.
func (a *App) Served(name string) uint64 {
	if m := a.members[name]; m != nil {
		return m.served.Load()
	}
	return 0
}

// Ask sends one Request from Client name and waits for the Response.
func (a *App) Ask(ctx context.Context, name string, payload []byte) (neta.Response, error) {
	m := a.members[name]
	if m == nil {
		return neta.Response{}, fmt.Errorf("unknown client %q", name)
	}
	return m.client.Request(ctx, payload)
}

// Load runs spec on every named sender in parallel and returns when all are done.
// A nil spec.Rate uses the live /load/rate value.
func (a *App) Load(ctx context.Context, senders []string, spec common.LoadSpec) (map[string]common.LoadResult, error) {
	for _, s := range senders {
		if a.members[s] == nil {
			return nil, fmt.Errorf("unknown client %q", s)
		}
	}
	if spec.Rate == nil {
		spec.Rate = &a.rate
	}
	a.loads.Add(1)
	defer a.loads.Done()
	var mu sync.Mutex
	results := map[string]common.LoadResult{}
	var wg sync.WaitGroup
	for _, s := range senders {
		m := a.members[s]
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := common.RunLoad(ctx, spec, func(sendCtx context.Context, payload []byte, done neta.Completion) error {
				return m.client.RequestAsync(sendCtx, payload, done)
			}, &m.metrics)
			mu.Lock()
			results[m.name] = r
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results, nil
}

// ConfiguredLoad returns the "load" section: senders, whether to start at
// launch, and the spec.
func (a *App) ConfiguredLoad() (senders []string, autoStart bool, spec common.LoadSpec, err error) {
	load := common.Child(a.config.Config(), "load")
	duration, err := common.Duration(load, "duration", 0)
	if err != nil {
		return nil, false, spec, err
	}
	spec = common.LoadSpec{
		Count:       int64(common.Int(load, "count", 0)),
		Duration:    duration,
		Inflight:    common.Int(load, "inflight", 128),
		PayloadSize: common.Int(load, "payload_size", 256),
	}
	return common.Strings(load, "senders"), common.Bool(load, "auto_start", false), spec, nil
}

func (a *App) totals() (common.Counts, uint64) {
	var c common.Counts
	var served uint64
	for _, m := range a.members {
		s := m.metrics.Snapshot()
		c.Sent += s.Sent
		c.OK += s.OK
		c.Failed += s.Failed
		c.Rejected += s.Rejected
		c.Backpressure += s.Backpressure
		served += m.served.Load()
	}
	return c, served
}

// Report logs fleet throughput and latency every stats interval until ctx ends.
func (a *App) Report(ctx context.Context) {
	ticker := time.NewTicker(a.interval)
	defer ticker.Stop()
	prev, prevServed := a.totals()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		cur, served := a.totals()
		d := cur.Sub(prev)
		summaries := make([]string, 0, len(a.order))
		for _, name := range a.order {
			if s := a.members[name].metrics.Latency.Drain(); s.Count > 0 {
				summaries = append(summaries, name+"{"+s.String()+"}")
			}
		}
		connected := 0
		for _, m := range a.members {
			if _, ok := m.client.Connection(); ok {
				connected++
			}
		}
		a.log.Info("stats",
			"connected", fmt.Sprintf("%d/%d", connected, len(a.members)),
			"ok_per_s", common.PerSecond(d.OK, a.interval),
			"failed", d.Failed, "rejected", d.Rejected, "backpressure", d.Backpressure,
			"served_per_s", common.PerSecond(served-prevServed, a.interval),
			"latency", strings.Join(summaries, " "))
		prev, prevServed = cur, served
	}
}

// Stop waits for running loads, then stops every Client and the logger.
func (a *App) Stop(ctx context.Context) {
	a.loads.Wait()
	var wg sync.WaitGroup
	for _, m := range a.members {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := m.client.Stop(ctx); err != nil {
				a.log.Warn("client stop", "client", m.name, "err", err)
			}
			if err := m.client.WaitCallbacks(context.Background()); err != nil {
				a.log.Warn("client callbacks", "client", m.name, "err", err)
			}
		}()
	}
	wg.Wait()
	a.closeLog()
}

const help = `commands:
  list                                          clients, their server and state
  send <client> <text>                          one Request from that client, print the Response
  load <client[,client...]|all> <count> <inflight> [rate] [size]   load from chosen clients
  rate <n>                                      change /load/rate live (goconfig, per sender; 0 = max)
  stats                                         totals per client
  quit`

// RunConsole reads commands until EOF, "quit" or ctx end.
func (a *App) RunConsole(ctx context.Context, in io.Reader, quit func()) {
	out := common.Output
	scanner := bufio.NewScanner(in)
	fmt.Fprintln(out, help)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "quit", "exit":
			quit()
			return
		case "help":
			fmt.Fprintln(out, help)
		case "list":
			for _, name := range a.order {
				m := a.members[name]
				_, bound := m.client.Connection()
				fmt.Fprintf(out, "%-16s server=%-8s %-22s bound=%t\n", name, m.server, m.address, bound)
			}
		case "send":
			if len(fields) < 3 {
				fmt.Fprintln(out, "usage: send <client> <text>")
				continue
			}
			rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			start := time.Now()
			resp, err := a.Ask(rctx, fields[1], []byte(strings.Join(fields[2:], " ")))
			cancel()
			if err != nil {
				fmt.Fprintf(out, "send from %s: %v\n", fields[1], err)
				continue
			}
			fmt.Fprintf(out, "response to %s in %v: status=%d payload=%q\n", fields[1], time.Since(start).Round(time.Microsecond), resp.Status, resp.Payload)
		case "load":
			if len(fields) < 4 {
				fmt.Fprintln(out, "usage: load <client[,client...]|all> <count> <inflight> [rate] [size]")
				continue
			}
			spec, err := serverapp.ParseLoad(fields[2:])
			if err != nil {
				fmt.Fprintln(out, err)
				continue
			}
			if len(fields) < 5 {
				spec.Rate = nil // no rate given: follow the live /load/rate
			}
			senders := a.order
			if fields[1] != "all" {
				senders = strings.Split(fields[1], ",")
			}
			go func() {
				results, err := a.Load(ctx, senders, spec)
				if err != nil {
					fmt.Fprintln(out, err)
					return
				}
				for name, r := range results {
					fmt.Fprintf(out, "load from %s done: %d requests in %v (%d/s)\n", name, r.Sent, r.Elapsed.Round(time.Millisecond), common.PerSecond(r.Sent, r.Elapsed))
				}
			}()
		case "rate":
			v, err := strconv.Atoi(strings.Join(fields[1:], ""))
			if err != nil {
				fmt.Fprintln(out, "usage: rate <requests-per-second-per-sender>")
				continue
			}
			if err := a.config.Replace("/load/rate", v); err != nil {
				fmt.Fprintf(out, "rate rejected by config schema: %v\n", err)
			}
		case "stats":
			for _, name := range a.order {
				m := a.members[name]
				c := m.metrics.Snapshot()
				fmt.Fprintf(out, "%-16s sent=%d ok=%d failed=%d rejected=%d backpressure=%d served=%d\n",
					name, c.Sent, c.OK, c.Failed, c.Rejected, c.Backpressure, m.served.Load())
			}
		default:
			fmt.Fprintln(out, "unknown command; type help")
		}
	}
}
