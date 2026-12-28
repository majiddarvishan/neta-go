package r5

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

const (
	KindUnoffered Kind = 7
	KindMalformed Kind = 8
)

type Stamp struct{ MonoNS, WallNS int64 }
type Clock interface {
	Now() Stamp
	Wait(context.Context, int64) error
}

type RealClock struct {
	origin time.Time
	spin   time.Duration
}

func NewRealClock() *RealClock { return NewRealClockWithSpin(100 * time.Microsecond) }

// A zero spin window retains timer-only pacing for controlled comparisons.
// High-rate pacing spends CPU on the final bounded window instead of relying
// on microsecond OS timer wakeups; this cost belongs to the generator metrics.
func NewRealClockWithSpin(spin time.Duration) *RealClock {
	return &RealClock{origin: time.Now(), spin: spin}
}
func (c *RealClock) Now() Stamp {
	n := time.Now()
	return Stamp{n.Sub(c.origin).Nanoseconds(), n.UnixNano()}
}
func (c *RealClock) Wait(ctx context.Context, target int64) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		wait := time.Duration(target - time.Since(c.origin).Nanoseconds())
		if wait <= 0 {
			return nil
		}
		if wait <= c.spin {
			continue
		}
		timer := time.NewTimer(wait - c.spin)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

type phaseCounters struct {
	planned                                                              uint64
	offered, accepted, rejected, completed, success, duplicates, pending atomic.Uint64
	start, end                                                           int64
	lastOffer, lastResult                                                atomic.Int64
}

type PhaseSummary struct {
	Phase              uint8  `json:"phase"`
	Planned            uint64 `json:"planned"`
	Offered            uint64 `json:"offered"`
	Unoffered          uint64 `json:"unoffered"`
	Accepted           uint64 `json:"accepted"`
	DirectRejects      uint64 `json:"direct_rejects"`
	Completed          uint64 `json:"completed"`
	UniqueSuccess      uint64 `json:"unique_success"`
	DuplicateCallbacks uint64 `json:"duplicate_callbacks"`
	Pending            uint64 `json:"pending"`
	StartNS            int64  `json:"start_ns"`
	EndNS              int64  `json:"end_ns"`
	LastOfferNS        int64  `json:"last_offer_ns"`
	LastResultNS       int64  `json:"last_result_ns"`
	DrainNS            int64  `json:"drain_ns"`
	LastOfferSlipNS    int64  `json:"last_offer_slip_ns"`
}

type Generator struct {
	Config   Config
	Clock    Clock
	Recorder *Recorder
	token    [16]byte
	phases   [3]phaseCounters
	wake     chan struct{}
	running  atomic.Bool
	closing  atomic.Bool
}

func ValidateConfig(c Config) error {
	if c.RunID == "" || len(c.RunID) > 256 || c.Sessions < 1 || c.Sessions > 100 || c.Rate < 1 || c.Rate > 1_000_000 {
		return errors.New("run ID, sessions (1..100), and rate (1..1000000) are required")
	}
	if c.Duration <= 0 || c.Duration > 2*time.Hour || c.Warmup < 0 || c.Warmup > time.Minute || c.Drain <= 0 || c.Drain > 35*time.Second || c.IdleBefore < 0 || c.IdleAfter < 0 || c.IdleBefore > 10*time.Minute || c.IdleAfter > 10*time.Minute {
		return errors.New("invalid duration, warmup, drain, or idle interval")
	}
	if c.Duration.Nanoseconds()*int64(c.Rate)%int64(time.Second) != 0 || c.Warmup.Nanoseconds()*int64(c.Rate)%int64(time.Second) != 0 {
		return errors.New("phase duration must define an integer number of requests")
	}
	if c.Mode != "P" && c.Mode != "M" && c.Mode != "T" {
		return errors.New("mode must be P, M, or T")
	}
	if c.Workload != "async" && c.Workload != "mixed" {
		return errors.New("workload must be async or mixed")
	}
	if c.Direction > 1 || c.SyncWorkers < 1 || c.SyncWorkers > 4096 || c.Queue < 1 || c.Queue > 1_000_000 {
		return errors.New("invalid direction or bounded Sync worker/queue capacity")
	}
	return nil
}

func NewGenerator(c Config, clock Clock, recorder *Recorder) (*Generator, error) {
	if err := ValidateConfig(c); err != nil {
		return nil, err
	}
	if clock == nil || recorder == nil {
		return nil, errors.New("clock and recorder required")
	}
	return &Generator{Config: c, Clock: clock, Recorder: recorder, token: RunToken(c.RunID), wake: make(chan struct{}, 1)}, nil
}

func (g *Generator) event(id Identity, kind Kind, result Result, meta Meta, bytes uint32, aux int64, stamp Stamp) {
	g.Recorder.Try(Event{ID: id.ID, Session: id.Session, Phase: id.Phase, Direction: id.Direction, Kind: kind, Result: result, Connection: meta.Connection, Sequence: meta.Sequence, Bytes: bytes, MonoNS: stamp.MonoNS, WallNS: stamp.WallNS, PlanNS: id.PlanNS, Aux: aux})
}

// Handle records entry before parsing and never performs file IO or retries Reply.
func (g *Generator) Handle(meta Meta, payload []byte, reply func([]byte) error) {
	g.HandleAt(g.Clock.Now(), meta, payload, reply)
}

func (g *Generator) HandleAt(entry Stamp, meta Meta, payload []byte, reply func([]byte) error) {
	id, err := DecodePayload(g.token, payload, g.Config.Sessions)
	if err != nil {
		g.event(Identity{ID: ^uint64(0), Session: ^uint32(0), Direction: 255}, KindMalformed, ResultWrong, meta, uint32(len(payload)), 0, entry)
		return
	}
	result := ResultOK
	g.event(id, KindHandler, result, meta, uint32(len(payload)), 0, entry)
	replyStart := g.Clock.Now()
	err = reply(payload)
	result = ResultOK
	if err != nil {
		result = ResultError
	}
	g.event(id, KindReply, result, meta, uint32(len(payload)), replyStart.MonoNS, g.Clock.Now())
}

func (g *Generator) Disconnect(meta Meta, err error) {
	result := ResultOK
	if err != nil {
		result = ResultError
	}
	aux := int64(0)
	if g.closing.Load() {
		aux = 1
	}
	var internal *EndpointInternalError
	if errors.As(err, &internal) {
		aux = -1
	}
	g.event(Identity{Phase: PhaseMeasure, Direction: g.Config.Direction}, KindDisconnect, result, meta, 0, aux, g.Clock.Now())
}

func (g *Generator) Summaries() []PhaseSummary {
	var summaries []PhaseSummary
	for phase := uint8(1); phase <= 2; phase++ {
		p := &g.phases[phase]
		if p.planned == 0 {
			continue
		}
		offered := p.offered.Load()
		last := p.lastResult.Load()
		offer := p.lastOffer.Load()
		drain := last - offer
		if drain < 0 {
			drain = 0
		}
		slip := offer - p.end
		if slip < 0 {
			slip = 0
		}
		summaries = append(summaries, PhaseSummary{Phase: phase, Planned: p.planned, Offered: offered, Unoffered: p.planned - offered, Accepted: p.accepted.Load(), DirectRejects: p.rejected.Load(), Completed: p.completed.Load(), UniqueSuccess: p.success.Load(), DuplicateCallbacks: p.duplicates.Load(), Pending: p.pending.Load(), StartNS: p.start, EndNS: p.end, LastOfferNS: offer, LastResultNS: last, DrainNS: drain, LastOfferSlipNS: slip})
	}
	return summaries
}

func storeMax(a *atomic.Int64, v int64) {
	for old := a.Load(); v > old; old = a.Load() {
		if a.CompareAndSwap(old, v) {
			return
		}
	}
}

func (g *Generator) offer(ctx context.Context, sender Sender, id Identity, syncCall bool) {
	p := &g.phases[id.Phase]
	payload := EncodePayload(g.token, id)
	p.pending.Add(1)
	markOffer := func(begin Stamp) {
		p.offered.Add(1)
		storeMax(&p.lastOffer, begin.MonoNS)
		g.event(id, KindOffer, ResultOK, Meta{}, PayloadSize, 0, begin)
	}
	var called atomic.Bool
	doneAt := func(r Reply, entry Stamp) {
		result := r.Result
		if result == ResultOK {
			if !bytes.Equal(r.Payload, payload[:]) {
				result = ResultWrong
			}
		}
		duplicate := called.Swap(true)
		aux := int64(0)
		if duplicate {
			aux = 1
		}
		g.event(id, KindCompletion, result, r.Meta, uint32(len(r.Payload)), aux, entry)
		if duplicate {
			p.duplicates.Add(1)
			return
		}
		p.completed.Add(1)
		if result == ResultOK {
			p.success.Add(1)
		}
		p.pending.Add(^uint64(0))
		storeMax(&p.lastResult, entry.MonoNS)
		select {
		case g.wake <- struct{}{}:
		default:
		}
	}
	if syncCall {
		begin := g.Clock.Now()
		r, err := sender.Sync(ctx, id.Session, payload[:])
		returned := r.Entry
		if returned.WallNS == 0 {
			returned = g.Clock.Now()
		}
		if r.Meta.Call.WallNS != 0 {
			begin = r.Meta.Call
		}
		markOffer(begin)
		if err != nil && r.Result == ResultOK {
			r.Result = ResultError
		}
		if r.Result == ResultReject {
			p.rejected.Add(1)
			p.pending.Add(^uint64(0))
			g.event(id, KindAdmission, ResultReject, r.Meta, PayloadSize, 0, returned)
		} else {
			// Public Sync does not expose independent admission for terminal results.
			p.accepted.Add(1)
			g.event(id, KindAdmission, ResultOK, r.Meta, PayloadSize, 1, returned)
			doneAt(r, returned)
		}
		return
	}
	done := func(r Reply) {
		entry := r.Entry
		if entry.WallNS == 0 {
			entry = g.Clock.Now()
		}
		doneAt(r, entry)
	}
	begin := g.Clock.Now()
	meta, err := sender.Async(ctx, id.Session, payload[:], done)
	returned := g.Clock.Now()
	if meta.Call.WallNS != 0 {
		begin = meta.Call
	}
	markOffer(begin)
	result := ResultOK
	if err != nil {
		result = ResultReject
		p.rejected.Add(1)
		if !called.Swap(true) {
			p.pending.Add(^uint64(0))
		}
	} else {
		p.accepted.Add(1)
	}
	// This is the API return, not the library's internal admission timestamp.
	g.event(id, KindAdmission, result, meta, PayloadSize, 0, returned)
}

func (g *Generator) runPhase(ctx context.Context, sender Sender, phase uint8, duration time.Duration) error {
	p := &g.phases[phase]
	p.planned = uint64(duration.Nanoseconds() * int64(g.Config.Rate) / int64(time.Second))
	if p.planned == 0 {
		return nil
	}
	start := g.Clock.Now()
	p.start = start.MonoNS
	p.end = p.start + duration.Nanoseconds()
	phaseCtx, cancel := context.WithCancel(ctx)
	jobs := make(chan Identity, g.Config.Queue)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	if g.Config.Workload == "mixed" {
		for n := 0; n < g.Config.SyncWorkers; n++ {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for id := range jobs {
					if phaseCtx.Err() == nil {
						g.offer(phaseCtx, sender, id, true)
					}
				}
			}()
		}
	}
	var injectErr error
	for k := uint64(0); k < p.planned; k++ {
		id := Identity{ID: k, Session: uint32(k % uint64(g.Config.Sessions)), Phase: phase, Direction: g.Config.Direction, PlanNS: p.start + int64(k)*int64(time.Second)/int64(g.Config.Rate)}
		if err := g.Clock.Wait(ctx, id.PlanNS); err != nil {
			injectErr = err
			break
		}
		if g.Config.Workload == "mixed" && k%2 == 0 {
			select {
			case jobs <- id:
			default:
				g.event(id, KindUnoffered, ResultReject, Meta{}, 0, 0, g.Clock.Now())
			}
		} else {
			g.offer(ctx, sender, id, false)
		}
	}
	close(jobs)
	workersDone := make(chan struct{})
	go func() { workers.Wait(); close(workersDone) }()
	// Drain includes queued Sync calls. It never stretches the planned load period.
	timer := time.NewTimer(g.Config.Drain)
	defer timer.Stop()
	workersFinished := false
	for {
		if workersFinished && p.pending.Load() == 0 {
			if injectErr != nil {
				return injectErr
			}
			return g.Clock.Wait(ctx, p.end)
		}
		select {
		case <-workersDone:
			workersFinished = true
			workersDone = nil
		case <-g.wake:
		case <-timer.C:
			return fmt.Errorf("phase %d: drain limit reached", phase)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (g *Generator) Run(ctx context.Context, sender Sender) error {
	if sender == nil {
		return errors.New("sender required")
	}
	if !g.running.CompareAndSwap(false, true) {
		return errors.New("generator is single-use")
	}
	if err := g.Clock.Wait(ctx, g.Clock.Now().MonoNS+g.Config.IdleBefore.Nanoseconds()); err != nil {
		return err
	}
	if g.Config.Warmup > 0 {
		if err := g.runPhase(ctx, sender, PhaseWarmup, g.Config.Warmup); err != nil {
			return err
		}
	}
	if err := g.runPhase(ctx, sender, PhaseMeasure, g.Config.Duration); err != nil {
		return err
	}
	return g.Clock.Wait(ctx, g.Clock.Now().MonoNS+g.Config.IdleAfter.Nanoseconds())
}
