package r5

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"
)

type testClock struct {
	mu sync.Mutex
	ns int64
}

func (c *testClock) Now() Stamp {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Stamp{c.ns, 1_700_000_000_000_000_000 + c.ns}
}
func (c *testClock) Wait(ctx context.Context, n int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	if n > c.ns {
		c.ns = n
	}
	c.mu.Unlock()
	return nil
}
func (c *testClock) advance(n int64) { c.mu.Lock(); c.ns += n; c.mu.Unlock() }

type funcSender struct {
	async    func(context.Context, uint32, []byte, func(Reply)) (Meta, error)
	syncCall func(context.Context, uint32, []byte) (Reply, error)
}

func (s funcSender) Async(c context.Context, n uint32, p []byte, d func(Reply)) (Meta, error) {
	return s.async(c, n, p, d)
}
func (s funcSender) Sync(c context.Context, n uint32, p []byte) (Reply, error) {
	if s.syncCall != nil {
		return s.syncCall(c, n, p)
	}
	var r Reply
	_, err := s.Async(c, n, p, func(v Reply) { r = v })
	return r, err
}
func testConfig() Config {
	return Config{RunID: "synthetic", Sessions: 10, Rate: 1000, Duration: 10 * time.Millisecond, Drain: 20 * time.Millisecond, Mode: "T", Workload: "async", SyncWorkers: 1, Queue: 1}
}
func testGenerator(t *testing.T, c Config) (*Generator, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	r, err := NewRecorder(&buf, 1024)
	if err != nil {
		t.Fatal(err)
	}
	g, err := NewGenerator(c, &testClock{}, r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return g, &buf
}
func readEvents(t *testing.T, g *Generator, b *bytes.Buffer) []Event {
	t.Helper()
	if err := g.Recorder.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := NewEventReader(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	var result []Event
	for {
		e, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, e)
	}
	return result
}

func TestGeneratorScheduleIndependentOfCompletionAndRejections(t *testing.T) {
	c := testConfig()
	c.Sessions = 3
	g, b := testGenerator(t, c)
	var ids []Identity
	sender := funcSender{async: func(_ context.Context, s uint32, p []byte, done func(Reply)) (Meta, error) {
		id, err := DecodePayload(g.token, p, c.Sessions)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		if s != uint32(id.ID%3) {
			t.Error("rerouted session")
		}
		g.Clock.(*testClock).advance(2_000_000)
		if id.ID%2 == 0 {
			return Meta{}, errors.New("capacity")
		}
		done(Reply{Payload: p, Meta: Meta{Connection: uint64(s + 1), Sequence: uint32(id.ID + 1)}})
		return Meta{}, nil
	}}
	if err := g.Run(context.Background(), sender); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 10 {
		t.Fatalf("skipped or retried: %d", len(ids))
	}
	for k, id := range ids {
		if id.ID != uint64(k) || id.PlanNS != int64(k)*1_000_000 {
			t.Fatalf("schedule reset: %+v", ids)
		}
	}
	s := g.Summaries()[0]
	if s.Offered != 10 || s.Accepted != 5 || s.DirectRejects != 5 || s.UniqueSuccess != 5 || s.Unoffered != 0 {
		t.Fatalf("conservation: %+v", s)
	}
	events := readEvents(t, g, b)
	if len(events) != 25 {
		t.Fatalf("events=%d", len(events))
	}
	if err := g.Run(context.Background(), sender); err == nil {
		t.Fatal("reused generator")
	}
}

func TestGeneratorDoesNotWaitForOutstandingResultsBeforeNextOffer(t *testing.T) {
	c := testConfig()
	c.Drain = time.Millisecond
	g, _ := testGenerator(t, c)
	calls := 0
	sender := funcSender{async: func(context.Context, uint32, []byte, func(Reply)) (Meta, error) { calls++; return Meta{}, nil }}
	if err := g.Run(context.Background(), sender); err == nil {
		t.Fatal("missing result should exhaust drain")
	}
	s := g.Summaries()[0]
	if calls != 10 || s.Pending != 10 || s.Offered != 10 {
		t.Fatalf("closed loop: %+v calls=%d", s, calls)
	}
}

func TestGeneratorWarmupAndMeasurementUseSeparateIdentities(t *testing.T) {
	c := testConfig()
	c.Warmup = 2 * time.Millisecond
	g, b := testGenerator(t, c)
	sender := funcSender{async: func(_ context.Context, _ uint32, p []byte, done func(Reply)) (Meta, error) {
		g.Handle(Meta{Connection: 9, Sequence: 7}, p, func(reply []byte) error { done(Reply{Payload: reply}); return nil })
		return Meta{}, nil
	}}
	if err := g.Run(context.Background(), sender); err != nil {
		t.Fatal(err)
	}
	phases := g.Summaries()
	if len(phases) != 2 || phases[0].Planned != 2 || phases[1].Planned != 10 || phases[0].Pending != 0 {
		t.Fatal(phases)
	}
	events := readEvents(t, g, b)
	found := map[uint8]bool{}
	for _, e := range events {
		if e.Kind == KindOffer && e.ID == 0 {
			found[e.Phase] = true
		}
	}
	if len(found) != 2 {
		t.Fatal("phase IDs merged")
	}
}

func TestGeneratorCorruptionDuplicateCallbackAndReplyErrorStayVisible(t *testing.T) {
	c := testConfig()
	c.Duration = time.Millisecond
	g, b := testGenerator(t, c)
	sender := funcSender{async: func(_ context.Context, _ uint32, p []byte, done func(Reply)) (Meta, error) {
		q := append([]byte(nil), p...)
		q[999] ^= 1
		done(Reply{Payload: q})
		done(Reply{Payload: p})
		g.Handle(Meta{}, p, func([]byte) error { return errors.New("reply capacity") })
		g.Handle(Meta{}, q, func([]byte) error { t.Error("corrupt request replied"); return nil })
		return Meta{}, nil
	}}
	if err := g.Run(context.Background(), sender); err != nil {
		t.Fatal(err)
	}
	s := g.Summaries()[0]
	if s.UniqueSuccess != 0 || s.Completed != 1 || s.DuplicateCallbacks != 1 || s.Pending != 0 {
		t.Fatal(s)
	}
	events := readEvents(t, g, b)
	wrong, duplicate, replyErr := false, false, false
	for _, e := range events {
		wrong = wrong || e.Result == ResultWrong
		duplicate = duplicate || (e.Kind == KindCompletion && e.Aux == 1)
		replyErr = replyErr || (e.Kind == KindReply && e.Result == ResultError)
	}
	if !wrong || !duplicate || !replyErr {
		t.Fatal("lost failure events")
	}
}

func TestGeneratorCancellationAccountsUnoffered(t *testing.T) {
	c := testConfig()
	g, _ := testGenerator(t, c)
	ctx, cancel := context.WithCancel(context.Background())
	sender := funcSender{async: func(_ context.Context, _ uint32, p []byte, done func(Reply)) (Meta, error) {
		done(Reply{Payload: p})
		cancel()
		return Meta{}, nil
	}}
	if err := g.Run(ctx, sender); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	s := g.Summaries()[0]
	if s.Offered != 1 || s.Unoffered != 9 {
		t.Fatal(s)
	}
}

func TestGeneratorMixedQueueIsBoundedAndDoesNotReroute(t *testing.T) {
	c := testConfig()
	c.Workload = "mixed"
	c.Duration = 20 * time.Millisecond
	c.Drain = time.Second
	g, b := testGenerator(t, c)
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	sender := funcSender{syncCall: func(ctx context.Context, _ uint32, p []byte) (Reply, error) {
		once.Do(func() { close(started) })
		select {
		case <-release:
		case <-ctx.Done():
		}
		return Reply{Payload: p}, ctx.Err()
	}, async: func(_ context.Context, _ uint32, p []byte, done func(Reply)) (Meta, error) {
		<-started
		done(Reply{Payload: p})
		return Meta{}, nil
	}}
	finished := make(chan error, 1)
	go func() { finished <- g.Run(context.Background(), sender) }()
	<-started
	// The scheduler must complete all Async offers while its Sync caller is held.
	deadline := time.After(time.Second)
	for g.phases[PhaseMeasure].offered.Load() < 10 {
		select {
		case <-deadline:
			t.Fatal("scheduler waited on Sync")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	s := g.Summaries()[0]
	if s.Unoffered == 0 || s.Planned != s.Offered+s.Unoffered {
		t.Fatal(s)
	}
	events := readEvents(t, g, b)
	missed := 0
	for _, e := range events {
		if e.Session != uint32(e.ID%10) {
			t.Fatal("rerouted")
		}
		if e.Kind == KindUnoffered {
			missed++
		}
	}
	if uint64(missed) != s.Unoffered {
		t.Fatal("missing explicit queue overflow")
	}
}

func TestPayloadValidatesEveryByteAndRunIdentity(t *testing.T) {
	token := RunToken("test")
	id := Identity{ID: 99, Session: 9, Phase: PhaseMeasure, Direction: 1, PlanNS: 12345}
	p := EncodePayload(token, id)
	got, err := DecodePayload(token, p[:], 10)
	if err != nil || got != id {
		t.Fatal(got, err)
	}
	for i := range p {
		p[i] ^= 1
		if _, err := DecodePayload(token, p[:], 10); err == nil {
			t.Fatalf("unchecked byte %d", i)
		}
		p[i] ^= 1
	}
	if _, err := DecodePayload(RunToken("other"), p[:], 10); err == nil {
		t.Fatal("wrong run")
	}
	if _, err := DecodePayload(token, p[:1023], 10); err == nil {
		t.Fatal("wrong size")
	}
}

func TestConfigRejectsInvalidOrOverflowingSchedules(t *testing.T) {
	for _, edit := range []func(*Config){func(c *Config) { c.Duration = 3 * time.Hour }, func(c *Config) { c.Rate = 1_000_001 }, func(c *Config) { c.Duration = time.Nanosecond }, func(c *Config) { c.Sessions = 0 }, func(c *Config) { c.Drain = 36 * time.Second }, func(c *Config) { c.Workload = "unknown" }, func(c *Config) { c.Queue = 0 }} {
		c := testConfig()
		edit(&c)
		if ValidateConfig(c) == nil {
			t.Fatal(c)
		}
	}
	c := testConfig()
	c.Duration = 2 * time.Hour
	c.Rate = 100000
	if ValidateConfig(c) != nil {
		t.Fatal("durability schedule rejected")
	}
}
