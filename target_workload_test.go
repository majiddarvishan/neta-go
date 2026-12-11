package neta

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Target-workload latency harness (advisory, test-only).
//
// It answers "at a FIXED offered rate, what latency does a message see?",
// which closed-loop benchmarks (send as fast as possible, report the mean)
// cannot. Each Session has a pacer that sends on a fixed schedule; latency
// is measured from the message's INTENDED send time, so a stalled sender is
// charged for its delay (no coordinated omission). Pacer lag (actual minus
// intended send time) is reported separately to expose harness distortion.
//
// The intended time travels inside the payload: the Server records one-way
// latency when OnRequest runs, the Client records round-trip latency when
// the Completion runs. Both peers share one process and one monotonic clock.
//
// A raw-TCP reference (length-prefixed frames, one goroutine per direction,
// no library) runs the same schedule to separate library cost from kernel
// and loopback cost.
//
// Enable with NETA_TARGET=1. Tunables:
//
//	NETA_TARGET_RATE      total offered messages/s across all Sessions (100000)
//	NETA_TARGET_SESSIONS  comma-separated Session counts (1,10,100)
//	NETA_TARGET_PAYLOAD   payload bytes, >= 16 (1024)
//	NETA_TARGET_SECONDS   measured seconds per scenario (10)
//	NETA_TARGET_WARMUP    warm-up seconds per scenario, not measured (2)
//	NETA_TARGET_IMPL      comma-separated: neta, neta-owned, raw (neta,neta-owned,raw)
//	NETA_TARGET_BUDGET_US latency budget in microseconds (2000)
//	NETA_TARGET_MAX_OUTSTANDING per-Session outstanding Request limit
//	                      (0 = library default 128, max 512). In-flight Requests ≈
//	                      rate per Session × latency (Little's law).
//	NETA_TARGET_OUT       optional file to append the report to
//
// Results are advisory evidence only (no SLA/baseline).

const targetHeaderBytes = 16 // uint64 message index + int64 intended offset (ns)

type targetConfig struct {
	rate     int
	sessions []int
	payload  int
	measure  time.Duration
	warmup   time.Duration
	impls    []string
	budget   time.Duration
	outPath  string
	// maxOutstanding overrides the per-Session outstanding Request limit
	// when non-zero.
	maxOutstanding int
}

func targetEnvInt(t *testing.T, name string, fallback, minimum int) int {
	t.Helper()
	raw := os.Getenv(name)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < minimum {
		t.Fatalf("%s must be an integer >= %d, got %q", name, minimum, raw)
	}
	return value
}

func loadTargetConfig(t *testing.T) targetConfig {
	t.Helper()
	config := targetConfig{
		rate:    targetEnvInt(t, "NETA_TARGET_RATE", 100000, 1),
		payload: targetEnvInt(t, "NETA_TARGET_PAYLOAD", 1024, targetHeaderBytes),
		measure: time.Duration(targetEnvInt(t, "NETA_TARGET_SECONDS", 10, 1)) * time.Second,
		warmup:  time.Duration(targetEnvInt(t, "NETA_TARGET_WARMUP", 2, 0)) * time.Second,
		budget:  time.Duration(targetEnvInt(t, "NETA_TARGET_BUDGET_US", 2000, 1)) * time.Microsecond,
		outPath: os.Getenv("NETA_TARGET_OUT"),
	}
	config.maxOutstanding = targetEnvInt(t, "NETA_TARGET_MAX_OUTSTANDING", 0, 0)
	if config.maxOutstanding > 512 {
		t.Fatalf("NETA_TARGET_MAX_OUTSTANDING must be 0..512 (library range), got %d", config.maxOutstanding)
	}
	if config.payload > int(maxFrameSize)-10 {
		t.Fatalf("NETA_TARGET_PAYLOAD %d exceeds the wire maximum %d", config.payload, int(maxFrameSize)-10)
	}
	sessions := os.Getenv("NETA_TARGET_SESSIONS")
	if sessions == "" {
		sessions = "1,10,100"
	}
	for _, field := range strings.Split(sessions, ",") {
		count, err := strconv.Atoi(strings.TrimSpace(field))
		if err != nil || count < 1 || count > 1000 {
			t.Fatalf("NETA_TARGET_SESSIONS entry %q must be 1..1000", field)
		}
		config.sessions = append(config.sessions, count)
	}
	impls := os.Getenv("NETA_TARGET_IMPL")
	if impls == "" {
		impls = "neta,neta-owned,raw"
	}
	for _, field := range strings.Split(impls, ",") {
		impl := strings.TrimSpace(field)
		switch impl {
		case "neta", "neta-owned", "raw":
			config.impls = append(config.impls, impl)
		default:
			t.Fatalf("NETA_TARGET_IMPL entry %q must be neta, neta-owned or raw", impl)
		}
	}
	return config
}

// targetRun holds one scenario's per-message samples. Index i belongs to
// exactly one Session and is written once per field; atomics keep the
// cross-goroutine hand-off explicit (the peers synchronize through TCP).
type targetRun struct {
	start    time.Time
	measured []bool  // message counted (scheduled after warm-up)
	sendLag  []int64 // actual - intended send time, ns
	oneWay   []int64 // Server receive - intended send, ns (0 = missing)
	roundTr  []int64 // Client Completion - intended send, ns (0 = missing)
	failed   atomic.Int64
	rejected atomic.Int64
	done     atomic.Int64
}

func (r *targetRun) now() int64 { return int64(time.Since(r.start)) }

func targetEncode(buf []byte, index uint64, intended int64) {
	binary.BigEndian.PutUint64(buf[0:8], index)
	binary.BigEndian.PutUint64(buf[8:16], uint64(intended))
}

func targetDecode(buf []byte) (uint64, int64, bool) {
	if len(buf) < targetHeaderBytes {
		return 0, 0, false
	}
	return binary.BigEndian.Uint64(buf[0:8]), int64(binary.BigEndian.Uint64(buf[8:16])), true
}

func (r *targetRun) recordOneWay(payload []byte) {
	index, intended, ok := targetDecode(payload)
	if !ok || index >= uint64(len(r.oneWay)) {
		return
	}
	atomic.StoreInt64(&r.oneWay[index], max(r.now()-intended, 1))
}

func (r *targetRun) recordRoundTrip(payload []byte) {
	index, intended, ok := targetDecode(payload)
	if !ok || index >= uint64(len(r.roundTr)) {
		r.failed.Add(1)
		r.done.Add(1)
		return
	}
	atomic.StoreInt64(&r.roundTr[index], max(r.now()-intended, 1))
	r.done.Add(1)
}

// targetSchedule paces one Session: message k of this Session is due at
// phase + k*interval after start. When the pacer wakes late it sends every
// due message at once; the lag is recorded and charged to latency.
func targetSchedule(run *targetRun, first, count int, interval, phase, warmup float64, send func(index int, intended int64) bool) {
	for k := 0; k < count; k++ {
		due := int64(phase + float64(k)*interval)
		if wait := due - run.now(); wait > 0 {
			time.Sleep(time.Duration(wait))
		}
		index := first + k
		run.measured[index] = float64(due) >= warmup
		run.sendLag[index] = run.now() - due
		if !send(index, due) {
			run.rejected.Add(1)
			run.done.Add(1)
		}
	}
}

type targetPeer interface {
	// send admits one message; false means local admission rejected it.
	send(payload []byte) bool
	close()
}

// --- neta implementation -------------------------------------------------

type targetNetaPeer struct {
	session *Session
	owned   bool
	handler CompletionHandler
}

func (p *targetNetaPeer) send(payload []byte) bool {
	var err error
	if p.owned {
		_, err = p.session.SendRequestOwned(payload, p.handler)
	} else {
		_, err = p.session.SendRequest(payload, p.handler)
	}
	return err == nil
}

func (p *targetNetaPeer) close() {}

func startTargetNeta(t *testing.T, run *targetRun, sessions int, owned bool, maxOutstanding int) ([]targetPeer, func()) {
	t.Helper()
	server, err := NewServer(
		WithServerListenAddress("127.0.0.1:0"),
		WithServerOnRequestHandler(func(session *Session, request Request) {
			run.recordOneWay(request.Payload)
			if err := session.SendResponse(request.Sequence, request.Payload, StatusOK); err != nil {
				run.failed.Add(1)
			}
		}),
	)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := server.Start(); err != nil {
		t.Fatalf("Server.Start: %v", err)
	}
	clients := make([]*Client, 0, sessions)
	peers := make([]targetPeer, 0, sessions)
	handler := func(response Response, err error) {
		if err != nil || response.Status != StatusOK {
			run.failed.Add(1)
			run.done.Add(1)
			return
		}
		run.recordRoundTrip(response.Payload)
	}
	for i := 0; i < sessions; i++ {
		options := []ClientOption{
			WithClientAddress(server.Addr().String()),
			WithClientSystemID("target-" + strconv.Itoa(i)),
		}
		if maxOutstanding > 0 {
			limit := uint32(maxOutstanding)
			options = append(options, WithClientSessionOptions(WithMaxOutstandingRequestsPerSession(limit)))
		}
		client, err := NewClient(options...)
		if err != nil {
			t.Fatalf("NewClient %d: %v", i, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = client.Connect(ctx)
		cancel()
		if err != nil {
			t.Fatalf("Client %d Connect: %v", i, err)
		}
		session, ok := client.CurrentSession()
		if !ok {
			t.Fatalf("Client %d has no Bound Session", i)
		}
		clients = append(clients, client)
		peers = append(peers, &targetNetaPeer{session: session, owned: owned, handler: handler})
	}
	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, client := range clients {
			_ = client.Stop(ctx)
		}
		_ = server.Stop(ctx)
	}
	return peers, stop
}

// --- raw TCP reference ---------------------------------------------------

// targetRawPeer writes 4-byte length-prefixed frames straight to the socket
// (one write per message, no batching, no queue, no admission control).
type targetRawPeer struct {
	conn   net.Conn
	header [4]byte
	frame  []byte
}

func (p *targetRawPeer) send(payload []byte) bool {
	p.frame = p.frame[:0]
	binary.BigEndian.PutUint32(p.header[:], uint32(len(payload)))
	p.frame = append(p.frame, p.header[:]...)
	p.frame = append(p.frame, payload...)
	_, err := p.conn.Write(p.frame)
	return err == nil
}

func (p *targetRawPeer) close() { _ = p.conn.Close() }

func targetReadFrames(conn net.Conn, onFrame func([]byte)) {
	reader := bufio.NewReaderSize(conn, 16<<10)
	var header [4]byte
	var body []byte
	for {
		if _, err := io.ReadFull(reader, header[:]); err != nil {
			return
		}
		size := int(binary.BigEndian.Uint32(header[:]))
		if cap(body) < size {
			body = make([]byte, size)
		}
		body = body[:size]
		if _, err := io.ReadFull(reader, body); err != nil {
			return
		}
		onFrame(body)
	}
}

func startTargetRaw(t *testing.T, run *targetRun, sessions, payload int) ([]targetPeer, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	var serverConns sync.WaitGroup
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			serverConns.Add(1)
			go func() {
				defer serverConns.Done()
				defer conn.Close()
				reply := make([]byte, 0, 4+payload)
				targetReadFrames(conn, func(body []byte) {
					run.recordOneWay(body)
					reply = reply[:0]
					reply = binary.BigEndian.AppendUint32(reply, uint32(len(body)))
					reply = append(reply, body...)
					if _, err := conn.Write(reply); err != nil {
						run.failed.Add(1)
					}
				})
			}()
		}
	}()
	peers := make([]targetPeer, 0, sessions)
	var readers sync.WaitGroup
	for i := 0; i < sessions; i++ {
		conn, err := net.Dial("tcp", listener.Addr().String())
		if err != nil {
			t.Fatalf("Dial %d: %v", i, err)
		}
		readers.Add(1)
		go func() {
			defer readers.Done()
			targetReadFrames(conn, run.recordRoundTrip)
		}()
		peers = append(peers, &targetRawPeer{conn: conn})
	}
	stop := func() {
		for _, peer := range peers {
			peer.close()
		}
		_ = listener.Close()
		readers.Wait()
		serverConns.Wait()
	}
	return peers, stop
}

// --- scenario driver and report -------------------------------------------

type targetLatency struct {
	samples        int
	p50, p99, p999 time.Duration
	max            time.Duration
	overBudget     int
}

// targetSummarize summarizes latencies measured from the intended send time.
// With fromActual it subtracts each message's pacer lag, giving latency from
// the moment the message was actually handed to the transport.
func targetSummarize(values, lag []int64, measured []bool, budget time.Duration, fromActual bool) (targetLatency, int) {
	samples := make([]int64, 0, len(values))
	missing := 0
	for i, value := range values {
		if !measured[i] {
			continue
		}
		if value <= 0 {
			missing++
			continue
		}
		if fromActual {
			value = max(value-max(lag[i], 0), 1)
		}
		samples = append(samples, value)
	}
	slices.Sort(samples)
	summary := targetLatency{samples: len(samples)}
	if len(samples) == 0 {
		return summary, missing
	}
	at := func(q float64) time.Duration {
		index := int(math.Ceil(q*float64(len(samples)))) - 1
		return time.Duration(samples[max(index, 0)])
	}
	summary.p50, summary.p99, summary.p999 = at(0.50), at(0.99), at(0.999)
	summary.max = time.Duration(samples[len(samples)-1])
	withinBudget, _ := slices.BinarySearch(samples, int64(budget)+1)
	summary.overBudget = len(samples) - withinBudget
	return summary, missing
}

func targetDuration(d time.Duration) string {
	switch {
	case d >= time.Millisecond:
		return fmt.Sprintf("%.2fms", float64(d)/float64(time.Millisecond))
	default:
		return fmt.Sprintf("%.0fµs", float64(d)/float64(time.Microsecond))
	}
}

func runTargetScenario(t *testing.T, config targetConfig, impl string, sessions int) string {
	t.Helper()
	perSessionRate := float64(config.rate) / float64(sessions)
	total := config.warmup + config.measure
	perSession := int(math.Ceil(perSessionRate * total.Seconds()))
	messages := perSession * sessions
	run := &targetRun{
		measured: make([]bool, messages),
		sendLag:  make([]int64, messages),
		oneWay:   make([]int64, messages),
		roundTr:  make([]int64, messages),
	}

	var peers []targetPeer
	var stop func()
	switch impl {
	case "neta":
		peers, stop = startTargetNeta(t, run, sessions, false, config.maxOutstanding)
	case "neta-owned":
		peers, stop = startTargetNeta(t, run, sessions, true, config.maxOutstanding)
	case "raw":
		peers, stop = startTargetRaw(t, run, sessions, config.payload)
	}

	runtime.GC()
	var memBefore, memAfter runtime.MemStats
	interval := float64(time.Second) / perSessionRate
	warmup := float64(config.warmup)
	var pacers sync.WaitGroup
	var cpuBefore, cpuAfter time.Duration
	var cpuOK bool
	var syscrBefore, syscwBefore, vcswBefore, ivcswBefore uint64
	var procOK bool
	measureStarted := make(chan struct{})

	run.start = time.Now()
	go func() {
		// Sample process counters at the warm-up boundary.
		time.Sleep(config.warmup)
		runtime.ReadMemStats(&memBefore)
		cpuBefore, cpuOK = benchmarkCPUTime()
		syscrBefore, syscwBefore, vcswBefore, ivcswBefore, procOK = targetProcCounters()
		close(measureStarted)
	}()
	for s, peer := range peers {
		pacers.Add(1)
		first := s * perSession
		phase := interval * float64(s) / float64(sessions) // stagger Sessions
		go func() {
			defer pacers.Done()
			buf := make([]byte, config.payload)
			for i := targetHeaderBytes; i < len(buf); i++ {
				buf[i] = byte(i)
			}
			targetSchedule(run, first, perSession, interval, phase, warmup, func(index int, intended int64) bool {
				payload := buf
				if impl == "neta-owned" {
					// Ownership transfers to the library: a fresh buffer each
					// time, as an application handing over its message would.
					payload = make([]byte, config.payload)
					copy(payload, buf)
				}
				targetEncode(payload, uint64(index), intended)
				return peer.send(payload)
			})
		}()
	}
	pacers.Wait()
	sendEnd := time.Since(run.start)
	<-measureStarted

	// Wait for every Completion (bounded).
	deadline := time.Now().Add(10 * time.Second)
	for run.done.Load() < int64(messages) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	measuredWall := time.Since(run.start) - config.warmup
	runtime.ReadMemStats(&memAfter)
	cpuAfter, _ = benchmarkCPUTime()
	syscr, syscw, vcsw, ivcsw, procAfterOK := targetProcCounters()
	stop()

	measuredCount := 0
	for _, m := range run.measured {
		if m {
			measuredCount++
		}
	}
	oneWay, oneWayMissing := targetSummarize(run.oneWay, run.sendLag, run.measured, config.budget, true)
	roundTrip, roundTripMissing := targetSummarize(run.roundTr, run.sendLag, run.measured, config.budget, true)
	scheduled, _ := targetSummarize(run.roundTr, run.sendLag, run.measured, config.budget, false)
	// Pacer lag can legitimately be 0, so it is summarized over every
	// measured message instead of through targetSummarize.
	lagSamples := make([]int64, 0, measuredCount)
	for i, m := range run.measured {
		if m {
			lagSamples = append(lagSamples, max(run.sendLag[i], 0))
		}
	}
	slices.Sort(lagSamples)
	var lagP99, lagMax time.Duration
	if n := len(lagSamples); n > 0 {
		lagP99 = time.Duration(lagSamples[int(math.Ceil(0.99*float64(n)))-1])
		lagMax = time.Duration(lagSamples[n-1])
	}

	offered := float64(measuredCount) / config.measure.Seconds()
	msgs := float64(max(measuredCount, 1))
	cpuCores, cpuPerMsg := "n/a", "n/a"
	if cpuOK {
		used := cpuAfter - cpuBefore
		cpuCores = fmt.Sprintf("%.2f", used.Seconds()/measuredWall.Seconds())
		cpuPerMsg = fmt.Sprintf("%.1fµs", float64(used)/float64(time.Microsecond)/msgs)
	}
	syscalls, switches := "n/a", "n/a"
	if procOK && procAfterOK {
		syscalls = fmt.Sprintf("r%.2f/w%.2f", float64(syscr-syscrBefore)/msgs, float64(syscw-syscwBefore)/msgs)
		switches = fmt.Sprintf("%.2f", float64((vcsw-vcswBefore)+(ivcsw-ivcswBefore))/msgs)
	}
	gcCount := memAfter.NumGC - memBefore.NumGC
	var gcMax time.Duration
	for i := memBefore.NumGC; i < memAfter.NumGC && i-memBefore.NumGC < 256; i++ {
		pause := time.Duration(memAfter.PauseNs[(i+255)%256])
		gcMax = max(gcMax, pause)
	}
	allocsPerMsg := float64(memAfter.Mallocs-memBefore.Mallocs) / msgs

	row := fmt.Sprintf("| %-10s | %4d | %7.0f | %8d | %d/%d/%d | %s / %s / %s / %s | %s / %s / %s / %s | %d | %s / %s / %s / %s | %d | %s / %s | %s | %s | %s | %s | %.1f | %d / %s |",
		impl, sessions, offered, roundTrip.samples,
		run.rejected.Load(), run.failed.Load(), max(oneWayMissing, roundTripMissing),
		targetDuration(oneWay.p50), targetDuration(oneWay.p99), targetDuration(oneWay.p999), targetDuration(oneWay.max),
		targetDuration(roundTrip.p50), targetDuration(roundTrip.p99), targetDuration(roundTrip.p999), targetDuration(roundTrip.max),
		roundTrip.overBudget,
		targetDuration(scheduled.p50), targetDuration(scheduled.p99), targetDuration(scheduled.p999), targetDuration(scheduled.max),
		scheduled.overBudget,
		targetDuration(lagP99), targetDuration(lagMax),
		cpuCores, cpuPerMsg, syscalls, switches, allocsPerMsg,
		gcCount, targetDuration(gcMax),
	)
	if sendEnd > total+time.Second {
		row += fmt.Sprintf(" pacer overran schedule by %s", targetDuration(sendEnd-total))
	}
	return row
}

func TestTargetWorkload(t *testing.T) {
	if os.Getenv("NETA_TARGET") == "" {
		t.Skip("set NETA_TARGET=1 to run the open-loop target-workload latency harness")
	}
	config := loadTargetConfig(t)
	header := []string{
		fmt.Sprintf("# neta-go target workload (ADVISORY, open loop) %s", time.Now().UTC().Format(time.RFC3339)),
		fmt.Sprintf("# rate=%d msg/s total, payload=%d B, measure=%s, warmup=%s, budget=%s, max-outstanding/Session=%s, GOMAXPROCS=%d, %s/%s %s",
			config.rate, config.payload, config.measure, config.warmup, targetDuration(config.budget), targetOutstandingLabel(config.maxOutstanding),
			runtime.GOMAXPROCS(0), runtime.GOOS, runtime.GOARCH, runtime.Version()),
		"# latency = p50 / p99 / p99.9 / max. 'one-way' and 'RTT' start when the message is handed to the transport (library+kernel cost);",
		"# 'RTT from schedule' starts at the INTENDED send time (adds pacer lag and sender-side queueing; no coordinated omission).",
		"| impl | sess | msg/s | samples | rej/fail/miss | one-way | RTT | RTT >budget | RTT from schedule | sched >budget | pacer lag p99/max | CPU cores | CPU/msg | syscalls/msg | ctxsw/msg | allocs/msg | GC n / max pause |",
		"|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|",
	}
	lines := append([]string(nil), header...)
	for _, sessions := range config.sessions {
		for _, impl := range config.impls {
			row := runTargetScenario(t, config, impl, sessions)
			t.Log(row)
			lines = append(lines, row)
		}
	}
	report := strings.Join(lines, "\n") + "\n"
	t.Log("\n" + report)
	if config.outPath != "" {
		file, err := os.OpenFile(config.outPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatalf("NETA_TARGET_OUT: %v", err)
		}
		defer file.Close()
		if _, err := file.WriteString(report); err != nil {
			t.Fatalf("NETA_TARGET_OUT write: %v", err)
		}
	}
}

func targetOutstandingLabel(limit int) string {
	if limit == 0 {
		return "default(128)"
	}
	return strconv.Itoa(limit)
}
