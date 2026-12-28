// Command r5 captures bounded diagnostic load traces. It never admits a lab or
// promotes a local run into D-078 performance qualification.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/majiddarvishan/neta-go/internal/r5"
)

type options struct {
	cfg                                                r5.Config
	role, implementation, address, output, scope, plan string
	finishBarrier                                      string
	planSHA                                            string
	capacity                                           int
	serveFor, readyTimeout                             time.Duration
	spinWindow                                         time.Duration
}

func parse(args []string) (options, error) {
	var o options
	f := flag.NewFlagSet("r5", flag.ContinueOnError)
	f.StringVar(&o.role, "role", "dry", "dry, client, or server")
	f.StringVar(&o.implementation, "implementation", "candidate", "candidate or reference")
	f.StringVar(&o.address, "address", "127.0.0.1:9705", "listen or remote address")
	f.StringVar(&o.output, "output", "", "fresh immediate child directory of artifacts/")
	f.StringVar(&o.scope, "scope", "local", "local, single-host, or lab-unqualified (does not admit environment)")
	f.StringVar(&o.plan, "plan", "", "r5_plan.py plan-and-admission.json; select one run-id")
	f.StringVar(&o.finishBarrier, "finish-barrier", "", "keep sockets open after load until this initially absent control file appears; required for bidirectional")
	f.StringVar(&o.cfg.RunID, "run-id", "", "preallocated run identity (required)")
	f.StringVar(&o.cfg.Mode, "mode", "T", "P, M, or T")
	f.StringVar(&o.cfg.Workload, "workload", "async", "async, mixed, or bidirectional")
	f.IntVar(&o.cfg.Sessions, "sessions", 1, "number of independent Clients")
	f.IntVar(&o.cfg.Rate, "rate", 1000, "aggregate planned requests per second")
	f.DurationVar(&o.cfg.Duration, "duration", 250*time.Millisecond, "measurement duration")
	f.DurationVar(&o.cfg.Warmup, "warmup", 0, "warmup duration, drained separately")
	f.DurationVar(&o.cfg.Drain, "drain", time.Second, "maximum drain after final injection")
	f.DurationVar(&o.cfg.IdleBefore, "idle-before", 0, "idle after Bind, before warmup")
	f.DurationVar(&o.cfg.IdleAfter, "idle-after", 0, "idle after drain with connections open")
	f.IntVar(&o.cfg.SyncWorkers, "sync-workers", 64, "bounded independent Sync callers")
	f.IntVar(&o.cfg.Queue, "sync-queue", 4096, "bounded Sync scheduling queue")
	f.IntVar(&o.capacity, "recorder-capacity", 65536, "bounded event queue slots")
	f.DurationVar(&o.spinWindow, "spin-window", 100*time.Microsecond, "bounded busy-wait window before each scheduled deadline; zero keeps timer-only diagnostic pacing")
	f.DurationVar(&o.serveFor, "serve-for", 0, "optional receiver lifetime after all sessions ready; zero waits for signal")
	f.DurationVar(&o.readyTimeout, "ready-timeout", 10*time.Second, "maximum wait for all sessions")
	if err := f.Parse(args); err != nil {
		return o, err
	}
	if f.NArg() != 0 {
		return o, errors.New("unexpected positional arguments")
	}
	if o.plan != "" {
		if err := applyPlan(&o); err != nil {
			return o, err
		}
	}
	if o.role != "dry" && o.role != "client" && o.role != "server" {
		return o, errors.New("invalid role")
	}
	if o.implementation != "candidate" && o.implementation != "reference" {
		return o, errors.New("invalid implementation")
	}
	if o.implementation == "reference" && o.cfg.Mode == "T" {
		return o, errors.New("reference has no T response-size contract")
	}
	if o.scope != "local" && o.scope != "single-host" && o.scope != "lab-unqualified" {
		return o, errors.New("invalid scope")
	}
	if o.scope == "lab-unqualified" && o.plan == "" {
		return o, errors.New("lab runs require a preallocated planner run ID")
	}
	if o.capacity < 1 || o.capacity > 4_194_304 || o.readyTimeout <= 0 || o.serveFor < 0 || o.spinWindow < 0 || o.spinWindow > time.Millisecond {
		return o, errors.New("invalid recorder capacity or lifecycle duration")
	}
	if o.finishBarrier != "" {
		if _, err := os.Lstat(o.finishBarrier); !os.IsNotExist(err) {
			return o, errors.New("finish barrier must be initially absent")
		}
	}
	c := o.cfg
	if c.Workload == "bidirectional" {
		if o.finishBarrier == "" {
			return o, errors.New("bidirectional requires an external finish barrier to prevent premature peer teardown")
		}
		if c.Rate%2 != 0 {
			return o, errors.New("bidirectional aggregate rate must be even")
		}
		c.Workload = "async"
		c.Rate /= 2
	}
	if err := r5.ValidateConfig(c); err != nil {
		return o, err
	}
	if o.scope == "local" || o.scope == "single-host" {
		host, _, err := net.SplitHostPort(o.address)
		if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
			return o, errors.New("local diagnostics require a numeric loopback address")
		}
		if o.scope == "local" && (o.cfg.Duration > 2*time.Second || o.cfg.Warmup > time.Second || o.cfg.IdleBefore != 0 || o.cfg.IdleAfter != 0 || (o.role != "dry" && o.cfg.Rate > 2000)) {
			return o, errors.New("local scope permits at most 2s, 1s warmup, no idle periods, and 2000 network requests/s")
		}
	}
	if o.output == "" {
		return o, errors.New("output directory required")
	}
	return o, nil
}

func applyPlan(o *options) error {
	data, err := os.ReadFile(o.plan)
	if err != nil {
		return err
	}
	loadedSHA := sha256.Sum256(data)
	o.planSHA = hex.EncodeToString(loadedSHA[:])
	var doc struct {
		Plan struct {
			Short         []json.RawMessage `json:"short_runs"`
			Durability    json.RawMessage   `json:"durability"`
			Supplementary []json.RawMessage `json:"supplementary"`
		} `json:"plan"`
	}
	if err = json.Unmarshal(data, &doc); err != nil {
		return err
	}
	all := append(doc.Plan.Short, doc.Plan.Durability)
	all = append(all, doc.Plan.Supplementary...)
	found := false
	for _, row := range all {
		var run struct {
			ID         string `json:"run_id"`
			Version    string `json:"version"`
			Mode       string `json:"mode"`
			Workload   string `json:"workload"`
			Sessions   int    `json:"sessions"`
			Rate       int    `json:"rate_per_second"`
			Duration   int    `json:"measure_seconds"`
			Warmup     int    `json:"warmup_seconds"`
			Drain      int    `json:"drain_limit_seconds"`
			IdleBefore int    `json:"idle_before_warmup_seconds"`
			IdleAfter  int    `json:"idle_after_drain_seconds"`
		}
		if err = json.Unmarshal(row, &run); err != nil {
			return err
		}
		if run.ID != o.cfg.RunID {
			continue
		}
		if found {
			return errors.New("duplicate run ID in plan")
		}
		found = true
		if run.Version == "reference" {
			o.implementation = "reference"
		} else if run.Version == "candidate" {
			o.implementation = "candidate"
		} else {
			return errors.New("invalid plan version")
		}
		o.cfg.Mode, o.cfg.Sessions, o.cfg.Rate = run.Mode, run.Sessions, run.Rate
		o.cfg.Workload = run.Workload
		if o.cfg.Workload == "" {
			o.cfg.Workload = "async"
		}
		if run.Duration < 1 || run.Duration > 7200 || run.Warmup < 0 || run.Warmup > 60 || run.Drain < 1 || run.Drain > 35 || run.IdleBefore < 0 || run.IdleBefore > 600 || run.IdleAfter < 0 || run.IdleAfter > 600 {
			return errors.New("plan seconds out of range before duration conversion")
		}
		o.cfg.Duration = time.Duration(run.Duration) * time.Second
		o.cfg.Warmup = time.Duration(run.Warmup) * time.Second
		o.cfg.Drain = time.Duration(run.Drain) * time.Second
		o.cfg.IdleBefore = time.Duration(run.IdleBefore) * time.Second
		o.cfg.IdleAfter = time.Duration(run.IdleAfter) * time.Second
	}
	if !found {
		return errors.New("run ID is not in this plan")
	}
	return nil
}

func digest(path string) (map[string]any, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return nil, err
	}
	return map[string]any{"bytes": n, "sha256": hex.EncodeToString(h.Sum(nil))}, nil
}

func writeJSON(path string, value any) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	err = enc.Encode(value)
	err = errors.Join(err, f.Sync(), f.Close())
	return err
}
func errText(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}

func run(ctx context.Context, o options) error {
	if o.scope == "lab-unqualified" && runtime.GOMAXPROCS(0) != 8 {
		return errors.New("lab-unqualified requires explicit GOMAXPROCS=8")
	}
	head, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		return err
	}
	status, err := exec.Command("git", "status", "--porcelain").Output()
	if err != nil {
		return err
	}
	binary, err := digest("/proc/self/exe")
	if err != nil {
		return fmt.Errorf("running Linux executable identity: %w", err)
	}
	if o.plan != "" {
		d, e := digest(o.plan)
		if e != nil {
			return e
		}
		if d["sha256"] != o.planSHA {
			return errors.New("plan changed after parsing")
		}
	}
	root, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return err
	}
	repo := strings.TrimSpace(string(root))
	artifactRoot := filepath.Join(repo, "artifacts")
	if err = os.MkdirAll(artifactRoot, 0700); err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(artifactRoot)
	if err != nil || real != artifactRoot {
		return errors.New("artifacts must not be a symlink")
	}
	out, err := filepath.Abs(o.output)
	if err != nil {
		return err
	}
	if filepath.Dir(out) != artifactRoot {
		return errors.New("output must be an immediate child of repository artifacts/")
	}
	if err = os.Mkdir(out, 0700); err != nil {
		return fmt.Errorf("preserve existing evidence; use a fresh directory: %w", err)
	}
	created := time.Now().UTC()
	events, err := os.OpenFile(filepath.Join(out, "events.bin"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	eventBuffer := bufio.NewWriterSize(events, 1<<20)
	rec, err := r5.NewRecorder(eventBuffer, o.capacity)
	if err != nil {
		_ = events.Close()
		return err
	}
	var clock r5.Clock = r5.NewRealClockWithSpin(o.spinWindow)
	clockInfo := map[string]any{"domain": "process-monotonic+unix-realtime", "shared_host_clock": false, "timestamp_field": "WallNS"}
	if o.scope == "single-host" {
		clock, err = r5.NewSharedClock(o.spinWindow)
		if err != nil {
			_ = rec.Close()
			_ = eventBuffer.Flush()
			_ = events.Close()
			return err
		}
		boot, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
		if e != nil {
			_ = rec.Close()
			_ = eventBuffer.Flush()
			_ = events.Close()
			return e
		}
		timeNS, e := os.Readlink("/proc/self/ns/time")
		if e != nil {
			_ = rec.Close()
			_ = eventBuffer.Flush()
			_ = events.Close()
			return e
		}
		clockInfo = map[string]any{"domain": "linux-clock-monotonic", "boot_id": strings.TrimSpace(string(boot)), "time_namespace": timeNS, "shared_host_clock": true, "timestamp_field": "WallNS", "utc_is_manifest_only": true}
	}
	engineCfg := o.cfg
	if engineCfg.Workload == "bidirectional" {
		engineCfg.Workload = "async"
		engineCfg.Rate /= 2
		if o.role == "server" {
			engineCfg.Direction = 1
			o.cfg.Direction = 1
		}
	}
	g, err := r5.NewGenerator(engineCfg, clock, rec)
	if err != nil {
		_ = rec.Close()
		_ = events.Close()
		return err
	}
	var endpoint r5.Endpoint
	var runErr error
	epcfg := r5.EndpointConfig{Implementation: o.implementation, Mode: o.cfg.Mode, Address: o.address, Sessions: o.cfg.Sessions, Hooks: r5.Hooks{Request: g.Handle, RequestAt: g.HandleAt, Now: clock.Now, Close: g.Disconnect}}
	if o.role == "client" {
		endpoint, runErr = r5.NewClientEndpoint(epcfg)
	} else if o.role == "server" {
		endpoint, runErr = r5.NewServerEndpoint(epcfg)
		if runErr == nil {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"listening": true, "address": endpoint.Address(), "run_id": o.cfg.RunID})
		}
	}
	resourcesFile, e := os.OpenFile(filepath.Join(out, "resources.csv"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		runErr = errors.Join(runErr, e)
	}
	var resources *r5.Resources
	if e == nil {
		resources = r5.StartResources(resourcesFile, clock, rec, func() any {
			if endpoint != nil {
				return endpoint.Snapshot()
			}
			return map[string]any{"transport": "none", "process_cost": "generator+recorder combined"}
		}, time.Second)
	}
	if runErr == nil && endpoint != nil {
		readyCtx, cancel := context.WithTimeout(ctx, o.readyTimeout)
		runErr = endpoint.Ready(readyCtx)
		cancel()
		if runErr == nil {
			ready := map[string]any{"run_id": o.cfg.RunID, "role": o.role, "address": endpoint.Address(), "ready": true}
			runErr = writeJSON(filepath.Join(out, "ready.json"), ready)
			if runErr == nil {
				_ = json.NewEncoder(os.Stdout).Encode(ready)
			}
		}
	}
	if runErr == nil {
		if o.role == "dry" {
			runErr = g.Run(ctx, drySender{g: g})
		} else if o.role == "client" || o.cfg.Workload == "bidirectional" {
			runErr = g.Run(ctx, endpoint)
		} else if o.serveFor > 0 {
			timer := time.NewTimer(o.serveFor)
			select {
			case <-ctx.Done():
			case <-timer.C:
			}
			timer.Stop()
		} else {
			<-ctx.Done()
		}
	}
	if runErr == nil && o.finishBarrier != "" {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"load_finished": true, "role": o.role, "run_id": o.cfg.RunID})
		runErr = waitBarrier(ctx, o.finishBarrier)
	}
	g.ExpectClose()
	lifecycle := map[string]any{}
	if endpoint != nil {
		begin := clock.Now()
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		stopErr := endpoint.Stop(stopCtx)
		cancel()
		end := clock.Now()
		lifecycle["stop"] = map[string]any{"start": begin, "end": end, "error": errText(stopErr)}
		begin = clock.Now()
		waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		waitErr := endpoint.WaitCallbacks(waitCtx)
		cancel()
		end = clock.Now()
		lifecycle["wait_callbacks"] = map[string]any{"start": begin, "end": end, "error": errText(waitErr)}
		runErr = errors.Join(runErr, stopErr, waitErr)
	}
	if resources != nil {
		runErr = errors.Join(runErr, resources.Close(), resourcesFile.Sync(), resourcesFile.Close())
	}
	runErr = errors.Join(runErr, rec.Close(), eventBuffer.Flush(), events.Sync(), events.Close())
	if stats := rec.Stats(); stats.Dropped != 0 || stats.WriteErrors != 0 {
		runErr = errors.Join(runErr, errors.New("recorder dropped events or failed writes; trace is incomplete"))
	}
	files := map[string]any{}
	for _, name := range []string{"events.bin", "resources.csv", "ready.json"} {
		d, e := digest(filepath.Join(out, name))
		if e == nil {
			files[name] = d
		} else if name != "ready.json" {
			runErr = errors.Join(runErr, e)
		}
	}
	if c, ok := clock.(interface{ Err() error }); ok {
		runErr = errors.Join(runErr, c.Err())
	}
	build, buildOK := debug.ReadBuildInfo()
	if !buildOK {
		runErr = errors.Join(runErr, errors.New("running build metadata unavailable"))
	}
	var snap any
	if endpoint != nil {
		snap = endpoint.Snapshot()
	}
	manifest := map[string]any{"schema": 1, "run_id": o.cfg.RunID, "config": o.cfg, "role": o.role, "implementation": o.implementation, "scope": o.scope, "created_utc": created, "finished_utc": time.Now().UTC(), "head": strings.TrimSpace(string(head)), "working_tree": string(status), "go": runtime.Version(), "gomaxprocs": runtime.GOMAXPROCS(0), "build": build, "binary": binary, "recorder": rec.Stats(), "files": files, "generator": g.Summaries(), "endpoint": snap, "lifecycle": lifecycle, "error": errText(runErr), "environment_admitted": false, "generator_120k_qualified": false, "actual_R5_execution": "NOT_ESTABLISHED_BY_THIS_TOOL", "performance_gate": "DISABLED", "admission_timestamp": "API return only, not internal admission; Sync acceptance is diagnostic", "process_metrics": "combined generator, recorder, transport, resource sampler; observer overhead unqualified"}
	if o.plan != "" {
		d, e := digest(o.plan)
		if e != nil {
			runErr = errors.Join(runErr, e)
		}
		if e == nil && d["sha256"] != o.planSHA {
			runErr = errors.Join(runErr, errors.New("plan changed during execution"))
		}
		manifest["plan"] = map[string]any{"loaded_sha256": o.planSHA, "after_execution": d}
	}
	manifest["error"] = errText(runErr)
	manifest["source_identity_scope"] = "checkout observed at process startup; running image is hashed via /proc/self/exe; build metadata identifies its compiled revision"
	manifest["finish_barrier_used"] = o.finishBarrier != ""
	manifest["clock"] = clockInfo
	if o.scope == "single-host" {
		manifest["actual_R5_execution"] = "R5_LOCAL_SINGLE_HOST_NOT_10G_QUALIFICATION"
	}
	manifest["recorder_file_buffer_bytes"] = 1 << 20
	manifest["pacing"] = map[string]any{"mode": "hybrid_timer_spin", "spin_window_ns": o.spinWindow.Nanoseconds(), "cpu_cost_in_process_metrics": true, "schedule_reset": false}
	if e = writeJSON(filepath.Join(out, "manifest.json"), manifest); e != nil {
		runErr = errors.Join(runErr, e)
	}
	fmt.Println("evidence:", out)
	return runErr
}

type drySender struct{ g *r5.Generator }

func (d drySender) Async(_ context.Context, _ uint32, p []byte, done func(r5.Reply)) (r5.Meta, error) {
	id, err := r5.DecodePayload(d.g.Token(), p, d.g.Config.Sessions)
	if err != nil {
		return r5.Meta{}, err
	}
	meta := r5.Meta{Connection: uint64(id.Session) + 1, Sequence: uint32(id.ID) + 1}
	d.g.Handle(meta, p, func(reply []byte) error { done(r5.Reply{Meta: meta, Payload: reply, Result: r5.ResultOK}); return nil })
	return meta, nil
}
func (d drySender) Sync(ctx context.Context, session uint32, p []byte) (r5.Reply, error) {
	var result r5.Reply
	_, err := d.Async(ctx, session, p, func(r r5.Reply) { result = r })
	return result, err
}

func waitBarrier(ctx context.Context, path string) error {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func main() {
	o, err := parse(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err = run(ctx, o); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
