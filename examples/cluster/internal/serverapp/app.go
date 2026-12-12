// Package serverapp is the cluster server: many Clients connect, send
// Requests and get Responses; the server can also send Requests to one chosen
// Client (by its Bind SystemID) and wait for the Response, including high load.
package serverapp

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
)

//go:embed schema.json
var Schema string

// App is one running server.
type App struct {
	config   *goconfig.Manager
	log      common.Logger
	closeLog func()
	server   *neta.Server
	echo     bool
	interval time.Duration

	received  atomic.Uint64 // inbound Requests
	responded atomic.Uint64 // Responses admitted
	respErr   atomic.Uint64 // SendResponse failures
	push      common.Metrics

	loads sync.WaitGroup
}

// New builds a server from a goconfig Manager (see config/server-*.json).
func New(config *goconfig.Manager) (*App, error) {
	root := config.Config()
	name := common.Str(root, "name", "cluster-server")
	appLog, libLog, closeLog, err := common.BuildLogger(common.ReadLoggerConfig(common.Child(root, "logger")), name)
	if err != nil {
		return nil, err
	}
	a := &App{config: config, log: appLog, closeLog: closeLog,
		echo: common.Str(common.Child(root, "response"), "mode", "echo") == "echo"}
	if a.interval, err = common.Interval(root); err != nil {
		closeLog()
		return nil, err
	}
	sessionOptions, err := common.SessionOptions(common.Child(root, "session"))
	if err != nil {
		closeLog()
		return nil, err
	}
	limits := common.Child(root, "limits")
	options := []neta.ServerOption{
		neta.WithServerListenAddress(common.Str(root, "listen", "")),
		neta.WithServerLogger(libLog),
		neta.WithServerWorkers(common.Workers(common.Child(root, "workers"))),
		neta.WithServerSessionOptions(sessionOptions...),
		neta.WithServerOnBoundHandler(func(systemID string) {
			a.log.Info("client connected", "system_id", systemID)
		}),
		neta.WithServerOnCloseHandler(func(systemID string, cause error, _ neta.SessionDiagnostics) {
			a.log.Info("client disconnected", "system_id", systemID, "cause", cause)
		}),
		neta.WithServerOnRequestHandler(a.onRequest),
	}
	if v := common.Int(limits, "max_bound_sessions", 0); v > 0 {
		options = append(options, neta.WithServerMaxBoundSessions(uint32(v)))
	}
	if v := common.Int(limits, "max_outstanding_requests", 0); v > 0 {
		options = append(options, neta.WithServerMaxOutstandingRequests(uint32(v)))
	}
	if v := common.Int(limits, "aggregate_queued_frames", 0); v > 0 {
		options = append(options, neta.WithServerMaxAggregateQueuedApplicationFrames(uint32(v)))
	}
	if v := common.Int(limits, "aggregate_queued_bytes", 0); v > 0 {
		options = append(options, neta.WithServerMaxAggregateQueuedApplicationBytes(uint64(v)))
	}
	if a.server, err = neta.NewServer(options...); err != nil {
		closeLog()
		return nil, err
	}
	return a, nil
}

var ack = []byte("ok")

// onRequest answers every Client Request. It runs on the library's
// Application workers; SendResponse only queues the frame. If the outgoing
// queue is full (Responses and pushed Requests share it) the handler waits
// briefly instead of dropping the Response.
func (a *App) onRequest(_ string, req neta.Request) {
	a.received.Add(1)
	payload := ack
	if a.echo {
		payload = req.Payload
	}
	err := common.SendWithRetry(func() error { return a.server.SendResponse(req, payload, neta.StatusOK) }, time.Second)
	if err != nil {
		a.log.Warn("response dropped", "err", err)
		a.respErr.Add(1)
		return
	}
	a.responded.Add(1)
}

// Start opens the listener.
func (a *App) Start() error {
	if err := a.server.Start(); err != nil {
		return err
	}
	a.log.Info("server listening", "addr", a.server.Addr().String())
	return nil
}

// Addr is the listening address after Start.
func (a *App) Addr() string { return a.server.Addr().String() }

// Server exposes the neta Server (used by tests).
func (a *App) Server() *neta.Server { return a.server }

// PushMetrics returns the metrics of server-originated Requests.
func (a *App) PushMetrics() *common.Metrics { return &a.push }

// ResponseErrors counts Responses that could not be queued.
func (a *App) ResponseErrors() uint64 { return a.respErr.Load() }

// Received is the number of Client Requests received so far.
func (a *App) Received() uint64 { return a.received.Load() }

// Ask sends one Request to systemID and waits for its Response.
func (a *App) Ask(ctx context.Context, systemID string, payload []byte) (neta.Response, error) {
	return a.server.Request(ctx, systemID, payload)
}

// Push sends load to one Client and waits until every Request completed.
func (a *App) Push(ctx context.Context, systemID string, spec common.LoadSpec) common.LoadResult {
	a.loads.Add(1)
	defer a.loads.Done()
	return common.RunLoad(ctx, spec, func(p []byte, done neta.CompletionHandler) (uint32, error) {
		return a.server.SendRequest(systemID, p, done)
	}, &a.push)
}

// Report logs throughput and latency every stats interval until ctx ends.
func (a *App) Report(ctx context.Context) {
	ticker := time.NewTicker(a.interval)
	defer ticker.Stop()
	prevRx, prevPush := a.received.Load(), a.push.Snapshot()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		rx, push := a.received.Load(), a.push.Snapshot()
		d := push.Sub(prevPush)
		a.log.Info("stats",
			"connections", len(a.server.Connections()),
			"requests_in_per_s", common.PerSecond(rx-prevRx, a.interval),
			"response_errors", a.respErr.Load(),
			"push_ok_per_s", common.PerSecond(d.OK, a.interval),
			"push_failed", d.Failed, "push_backpressure", d.Backpressure,
			"push_latency", a.push.Latency.Drain().String())
		prevRx, prevPush = rx, push
	}
}

// Stop waits for running loads, then stops the server and the logger.
func (a *App) Stop(ctx context.Context) error {
	a.loads.Wait()
	err := a.server.Stop(ctx)
	a.closeLog()
	return err
}

const help = `commands:
  list                                        connected clients
  send <system-id> <text>                     one Request, print the Response
  load <system-id> <count> <inflight> [rate] [size]   push load to one client (rate 0 = max)
  stats                                       totals
  quit`

// RunConsole reads commands until EOF, "quit" or ctx end. Loads run in the
// background so the console stays responsive.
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
			conns := a.server.Connections()
			sort.Slice(conns, func(i, j int) bool { return conns[i].SystemID < conns[j].SystemID })
			for _, c := range conns {
				fmt.Fprintf(out, "%-20s %-22v pending=%d\n", c.SystemID, c.RemoteAddr, c.Stats.PendingRequests)
			}
			fmt.Fprintf(out, "%d connected\n", len(conns))
		case "send":
			if len(fields) < 3 {
				fmt.Fprintln(out, "usage: send <system-id> <text>")
				continue
			}
			rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			start := time.Now()
			resp, err := a.Ask(rctx, fields[1], []byte(strings.Join(fields[2:], " ")))
			cancel()
			if err != nil {
				fmt.Fprintf(out, "send %s: %v\n", fields[1], err)
				continue
			}
			fmt.Fprintf(out, "response from %s in %v: status=%d payload=%q\n", fields[1], time.Since(start).Round(time.Microsecond), resp.Status, resp.Payload)
		case "load":
			spec, err := ParseLoad(fields[2:])
			if len(fields) < 4 || err != nil {
				fmt.Fprintln(out, "usage: load <system-id> <count> <inflight> [rate] [size]", err)
				continue
			}
			target := fields[1]
			go func() {
				r := a.Push(ctx, target, spec)
				fmt.Fprintf(out, "load to %s done: %d requests in %v (%d/s)\n", target, r.Sent, r.Elapsed.Round(time.Millisecond), common.PerSecond(r.Sent, r.Elapsed))
			}()
		case "stats":
			c := a.push.Snapshot()
			fmt.Fprintf(out, "requests in=%d responses=%d response_errors=%d | push sent=%d ok=%d failed=%d rejected=%d backpressure=%d\n",
				a.received.Load(), a.responded.Load(), a.respErr.Load(), c.Sent, c.OK, c.Failed, c.Rejected, c.Backpressure)
		default:
			fmt.Fprintln(out, "unknown command; type help")
		}
	}
}

// ParseLoad parses "<count> <inflight> [rate] [size]".
func ParseLoad(args []string) (common.LoadSpec, error) {
	nums := make([]int64, 4)
	nums[3] = 256
	if len(args) < 2 {
		return common.LoadSpec{}, fmt.Errorf("need count and inflight")
	}
	for i := 0; i < len(args) && i < 4; i++ {
		v, err := strconv.ParseInt(args[i], 10, 64)
		if err != nil || v < 0 {
			return common.LoadSpec{}, fmt.Errorf("bad number %q", args[i])
		}
		nums[i] = v
	}
	rate := new(atomic.Int64)
	rate.Store(nums[2])
	return common.LoadSpec{Count: nums[0], Inflight: int(nums[1]), Rate: rate, PayloadSize: int(nums[3])}, nil
}
