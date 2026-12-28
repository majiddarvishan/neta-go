package r5

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRecorderLayoutAndRoundTrip(t *testing.T) {
	golden := Event{
		ID: 0x0807060504030201, Session: 0x0c0b0a09,
		Phase: 0x0d, Direction: 0x0e, Kind: 0x0f, Result: 0x10,
		Connection: 0x1817161514131211, Sequence: 0x1c1b1a19, Bytes: 0x201f1e1d,
		MonoNS: 0x2827262524232221, WallNS: 0x302f2e2d2c2b2a29,
		PlanNS: 0x3837363534333231, Aux: 0x403f3e3d3c3b3a39,
	}
	events := []Event{
		golden,
		{},
		{ID: math.MaxUint64, Session: math.MaxUint32, Phase: PhaseWarmup,
			Direction: 255, Kind: KindDisconnect, Result: ResultWrong,
			Connection: math.MaxUint64, Sequence: math.MaxUint32, Bytes: math.MaxUint32,
			MonoNS: math.MinInt64, WallNS: math.MaxInt64, PlanNS: -1, Aux: -123456789},
		{Phase: PhaseMeasure, Kind: KindCompletion, Result: ResultTimeout},
	}
	var out bytes.Buffer
	r, err := NewRecorder(&out, len(events))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if !r.Try(e) {
			t.Fatal("unexpected queue drop")
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	wantHeader := []byte{'N', 'E', 'T', 'A', 'R', '5', 'E', 'V', 1, 0, 0, 0, 64, 0, 0, 0}
	if !bytes.Equal(out.Bytes()[:16], wantHeader) {
		t.Fatalf("header = %x, want %x", out.Bytes()[:16], wantHeader)
	}
	wantRecord := make([]byte, 64)
	for i := range wantRecord {
		wantRecord[i] = byte(i + 1)
	}
	if !bytes.Equal(out.Bytes()[16:80], wantRecord) {
		t.Fatalf("record layout = %x, want %x", out.Bytes()[16:80], wantRecord)
	}
	if got, want := out.Len(), 16+64*len(events); got != want {
		t.Fatalf("stream size = %d, want %d", got, want)
	}
	reader, err := NewEventReader(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range events {
		got, err := reader.Next()
		if err != nil || got != want {
			t.Fatalf("event %d = %+v, %v; want %+v", i, got, err, want)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := reader.Next(); err != io.EOF {
			t.Fatalf("boundary error = %v, want EOF", err)
		}
	}
	checkRecorderCounts(t, r, uint64(len(events)), uint64(len(events)), 0, 0)
}

func TestRecorderConstantsAndStatsJSON(t *testing.T) {
	results := []Result{ResultOK, ResultReject, ResultBusy, ResultTimeout, ResultStatus, ResultError, ResultWrong}
	for i, result := range results {
		if result != Result(i) {
			t.Fatalf("result %d = %d", i, result)
		}
	}
	kinds := []Kind{KindOffer, KindAdmission, KindHandler, KindReply, KindCompletion, KindDisconnect}
	for i, kind := range kinds {
		if kind != Kind(i+1) {
			t.Fatalf("kind %d = %d", i, kind)
		}
	}
	if PhaseWarmup != 1 || PhaseMeasure != 2 {
		t.Fatal("incorrect phase values")
	}
	b, err := json.Marshal(RecorderStats{1, 2, 3, 4, 5})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"attempted":1,"recorded":2,"dropped":3,"write_errors":4,"queue_high_water":5}`
	if string(b) != want {
		t.Fatalf("stats JSON = %s, want %s", b, want)
	}
}

func TestEventReaderInvalidAndTruncatedStreams(t *testing.T) {
	var out bytes.Buffer
	r, err := NewRecorder(&out, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Try(Event{ID: 123}) {
		t.Fatal("unexpected drop")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	data := out.Bytes()
	if _, err := NewEventReader(nil); err == nil {
		t.Fatal("nil reader accepted")
	}
	for n := 0; n < 16; n++ {
		if _, err := NewEventReader(bytes.NewReader(data[:n])); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("header length %d error = %v, want unexpected EOF", n, err)
		}
	}
	for _, offset := range []int{0, 7, 8, 11, 12, 15} {
		bad := bytes.Clone(data)
		bad[offset] ^= 0x80
		if _, err := NewEventReader(bytes.NewReader(bad)); err == nil {
			t.Fatalf("malformed header at %d accepted", offset)
		}
	}
	for n := 0; n < 64; n++ {
		reader, err := NewEventReader(bytes.NewReader(data[:16+n]))
		if err != nil {
			t.Fatal(err)
		}
		_, err = reader.Next()
		want := io.ErrUnexpectedEOF
		if n == 0 {
			want = io.EOF
		}
		if err != want {
			t.Fatalf("record length %d error = %v, want %v", n, err, want)
		}
		if _, again := reader.Next(); again != want {
			t.Fatalf("record length %d retry = %v, want persistent %v", n, again, want)
		}
	}
	// A complete first record must not hide a truncated tail.
	reader, err := NewEventReader(io.MultiReader(bytes.NewReader(data), bytes.NewReader([]byte{1, 2, 3})))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Next(); err != io.ErrUnexpectedEOF {
		t.Fatalf("tail error = %v", err)
	}
}

func TestNewRecorderInvalidCapacityAndWriter(t *testing.T) {
	for _, capacity := range []int{-1, 0} {
		var out bytes.Buffer
		if r, err := NewRecorder(&out, capacity); err == nil || r != nil {
			t.Fatalf("capacity %d: recorder = %v, error = %v", capacity, r, err)
		}
		if out.Len() != 0 {
			t.Fatal("invalid capacity wrote header")
		}
	}
	if r, err := NewRecorder(nil, 1); err == nil || r != nil {
		t.Fatalf("nil writer: recorder = %v, error = %v", r, err)
	}
	boom := errors.New("header failed")
	if r, err := NewRecorder(recordWriterFunc(func([]byte) (int, error) { return 0, boom }), 1); r != nil || !errors.Is(err, boom) {
		t.Fatalf("header failure: recorder = %v, error = %v", r, err)
	}
}

// blockedRecordWriter passes the header, then blocks the first record write.
// This also gives deterministic queue occupancy without timing the consumer.
type blockedRecordWriter struct {
	out     bytes.Buffer
	started chan struct{}
	release chan struct{}
	writes  int
}

func (w *blockedRecordWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == 2 {
		close(w.started)
		<-w.release
	}
	return w.out.Write(p)
}

func TestRecorderBlockedWriterSaturationAndFlush(t *testing.T) {
	w := &blockedRecordWriter{started: make(chan struct{}), release: make(chan struct{})}
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(w.release) }) })
	r, err := NewRecorder(w, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Try(Event{ID: 1}) {
		t.Fatal("first event dropped")
	}
	waitRecorderSignal(t, w.started)
	if !r.Try(Event{ID: 2}) || !r.Try(Event{ID: 3}) {
		t.Fatal("bounded queue did not accept two waiting records")
	}
	const attempts = 10000
	tried := make(chan struct{})
	var unexpected atomic.Bool
	go func() {
		defer close(tried)
		for i := 0; i < attempts; i++ {
			if r.Try(Event{ID: uint64(i + 4)}) {
				unexpected.Store(true)
			}
		}
	}()
	waitRecorderSignal(t, tried)
	if unexpected.Load() {
		t.Fatal("accepted event into a full queue")
	}
	if got := r.Stats().QueueHighWater; got != 2 {
		t.Fatalf("queue high water = %d, want 2", got)
	}
	closed := make(chan error, 1)
	go func() { closed <- r.Close() }()
	// Close must not report a successful flush while the writer is blocked.
	select {
	case err := <-closed:
		t.Fatalf("Close returned before the blocked write finished: %v", err)
	default:
	}
	release.Do(func() { close(w.release) })
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not finish after releasing writer")
	}
	checkRecorderCounts(t, r, attempts+3, 3, attempts, 0)
	reader, err := NewEventReader(bytes.NewReader(w.out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for id := uint64(1); id <= 3; id++ {
		e, err := reader.Next()
		if err != nil || e.ID != id {
			t.Fatalf("flushed event = %+v, %v; want ID %d", e, err, id)
		}
	}
	if _, err := reader.Next(); err != io.EOF {
		t.Fatalf("unexpected tail: %v", err)
	}
}

type recordWriterFunc func([]byte) (int, error)

func (f recordWriterFunc) Write(p []byte) (int, error) { return f(p) }

func TestRecorderProgressingShortWrites(t *testing.T) {
	var out bytes.Buffer
	w := recordWriterFunc(func(p []byte) (int, error) {
		if len(p) > 3 {
			p = p[:3]
		}
		return out.Write(p)
	})
	r, err := NewRecorder(w, 16)
	if err != nil {
		t.Fatal(err)
	}
	for id := uint64(0); id < 16; id++ {
		if !r.Try(Event{ID: id}) {
			t.Fatalf("unexpected drop at %d", id)
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	checkRecorderCounts(t, r, 16, 16, 0, 0)
	reader, err := NewEventReader(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for id := uint64(0); id < 16; id++ {
		e, err := reader.Next()
		if err != nil || e.ID != id {
			t.Fatalf("event = %+v, %v; want ID %d", e, err, id)
		}
	}
	if _, err := reader.Next(); err != io.EOF {
		t.Fatalf("unexpected tail: %v", err)
	}
}

func TestRecorderWriteFailuresDrainAndCount(t *testing.T) {
	boom := errors.New("record write failed")
	tests := []struct {
		name string
		fail func([]byte) (int, error)
		want error
	}{
		{"error", func([]byte) (int, error) { return 0, boom }, boom},
		{"partial_error", func([]byte) (int, error) { return 7, boom }, boom},
		{"full_error", func(p []byte) (int, error) { return len(p), boom }, boom},
		{"no_progress", func([]byte) (int, error) { return 0, nil }, io.ErrShortWrite},
		{"negative_count", func([]byte) (int, error) { return -1, nil }, nil},
		{"excess_count", func(p []byte) (int, error) { return len(p) + 1, nil }, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			var unblock sync.Once
			t.Cleanup(func() { unblock.Do(func() { close(release) }) })
			writes := 0
			w := recordWriterFunc(func(p []byte) (int, error) {
				writes++
				if writes == 1 { // header succeeds
					return len(p), nil
				}
				if writes == 2 {
					close(started)
					<-release
				}
				return tt.fail(p)
			})
			r, err := NewRecorder(w, 4)
			if err != nil {
				t.Fatal(err)
			}
			if !r.Try(Event{ID: 1}) {
				t.Fatal("first event dropped")
			}
			waitRecorderSignal(t, started)
			for id := uint64(2); id <= 5; id++ {
				if !r.Try(Event{ID: id}) {
					t.Fatalf("queued event %d dropped", id)
				}
			}
			unblock.Do(func() { close(release) })
			err = r.Close()
			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("Close error = %v, want %v", err, tt.want)
			}
			if again := r.Close(); again != err {
				t.Fatalf("non-deterministic Close error: %v then %v", err, again)
			}
			if r.Try(Event{ID: 6}) {
				t.Fatal("accepted event after Close")
			}
			checkRecorderCounts(t, r, 6, 0, 6, 1)
			if writes != 2 {
				t.Fatalf("writes after stream failure = %d, want header plus one failure", writes)
			}
		})
	}
}

func TestRecorderPartialFailureKeepsSuccessfulPrefix(t *testing.T) {
	boom := errors.New("disk failed after prefix")
	var out bytes.Buffer
	started, release := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	t.Cleanup(func() { unblock.Do(func() { close(release) }) })
	writes := 0
	w := recordWriterFunc(func(p []byte) (int, error) {
		writes++
		if writes == 3 {
			close(started)
			<-release
			n, _ := out.Write(p[:7])
			return n, boom
		}
		return out.Write(p)
	})
	r, err := NewRecorder(w, 4)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Try(Event{ID: 1}) || !r.Try(Event{ID: 2}) {
		t.Fatal("unexpected initial drop")
	}
	waitRecorderSignal(t, started)
	for id := uint64(3); id <= 6; id++ {
		if !r.Try(Event{ID: id}) {
			t.Fatalf("queued event %d dropped", id)
		}
	}
	unblock.Do(func() { close(release) })
	if err := r.Close(); !errors.Is(err, boom) {
		t.Fatalf("Close error = %v", err)
	}
	checkRecorderCounts(t, r, 6, 1, 5, 1)
	if writes != 3 || out.Len() != 16+64+7 {
		t.Fatalf("invalid failed-stream tail: writes=%d bytes=%d", writes, out.Len())
	}
	reader, err := NewEventReader(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if e, err := reader.Next(); err != nil || e.ID != 1 {
		t.Fatalf("successful prefix = %+v, %v", e, err)
	}
	if _, err := reader.Next(); err != io.ErrUnexpectedEOF {
		t.Fatalf("partial failed record = %v, want unexpected EOF", err)
	}
}

func TestRecorderEmptyClose(t *testing.T) {
	var out bytes.Buffer
	r, err := NewRecorder(&out, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	checkRecorderCounts(t, r, 0, 0, 0, 0)
	reader, err := NewEventReader(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Next(); err != io.EOF {
		t.Fatalf("empty stream: %v", err)
	}
	if allocations := testing.AllocsPerRun(100, func() { r.Try(Event{}) }); allocations != 0 {
		t.Fatalf("Try allocated %v times per call", allocations)
	}
	checkRecorderCounts(t, r, 101, 0, 101, 0) // AllocsPerRun includes one warmup.
}

func TestRecorderConcurrentTryClose(t *testing.T) {
	const producers, perProducer, closers = 12, 1000, 8
	var out bytes.Buffer
	r, err := NewRecorder(&out, 128)
	if err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Uint64
	var producersWG, closersWG sync.WaitGroup
	start := make(chan struct{})
	for p := 0; p < producers; p++ {
		producersWG.Add(1)
		go func(p int) {
			defer producersWG.Done()
			<-start
			for i := 0; i < perProducer; i++ {
				if r.Try(Event{ID: uint64(p*perProducer + i), Session: uint32(p)}) {
					accepted.Add(1)
				}
				_ = r.Stats()
			}
		}(p)
	}
	closeErrors := make(chan error, closers)
	for i := 0; i < closers; i++ {
		closersWG.Add(1)
		go func() {
			defer closersWG.Done()
			<-start
			closeErrors <- r.Close()
		}()
	}
	close(start)
	producersWG.Wait()
	closersWG.Wait()
	close(closeErrors)
	for err := range closeErrors {
		if err != nil {
			t.Fatal(err)
		}
	}
	if r.Try(Event{ID: math.MaxUint64}) {
		t.Fatal("accepted post-close event")
	}
	total := uint64(producers*perProducer + 1)
	checkRecorderCounts(t, r, total, accepted.Load(), total-accepted.Load(), 0)
	if r.Stats().QueueHighWater > 128 {
		t.Fatal("high water exceeds capacity")
	}
	reader, err := NewEventReader(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[uint64]bool) // test-only reconciliation; recorder has no map
	for {
		e, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if seen[e.ID] || e.ID >= producers*perProducer || e.Session != uint32(e.ID/perProducer) {
			t.Fatalf("duplicate or malformed event: %+v", e)
		}
		seen[e.ID] = true
	}
	if uint64(len(seen)) != accepted.Load() {
		t.Fatalf("read %d events, accepted %d", len(seen), accepted.Load())
	}
}

type closeTrackingWriter struct {
	bytes.Buffer
	closed bool
}

func (w *closeTrackingWriter) Close() error {
	w.closed = true
	return nil
}

func TestRecorderFlushNoLossAndWriterOwnership(t *testing.T) {
	const count = 512
	var w closeTrackingWriter
	r, err := NewRecorder(&w, count)
	if err != nil {
		t.Fatal(err)
	}
	for id := uint64(0); id < count; id++ {
		if !r.Try(Event{ID: id, Aux: -int64(id)}) {
			t.Fatalf("unexpected drop at %d", id)
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if w.closed {
		t.Fatal("recorder closed caller-owned writer")
	}
	checkRecorderCounts(t, r, count, count, 0, 0)
	reader, err := NewEventReader(bytes.NewReader(w.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for id := uint64(0); id < count; id++ {
		e, err := reader.Next()
		if err != nil || e.ID != id || e.Aux != -int64(id) {
			t.Fatalf("event %d = %+v, %v", id, e, err)
		}
	}
	if _, err := reader.Next(); err != io.EOF {
		t.Fatalf("unexpected stream tail: %v", err)
	}
}

func checkRecorderCounts(t *testing.T, r *Recorder, attempted, recorded, dropped, writeErrors uint64) {
	t.Helper()
	s := r.Stats()
	if s.Attempted != attempted || s.Recorded != recorded || s.Dropped != dropped || s.WriteErrors != writeErrors {
		t.Fatalf("stats = %+v; want attempted=%d recorded=%d dropped=%d write_errors=%d", s, attempted, recorded, dropped, writeErrors)
	}
	if s.Attempted != s.Recorded+s.Dropped {
		t.Fatalf("unreconciled stats: %+v", s)
	}
}

func waitRecorderSignal(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for recorder operation")
	}
}
