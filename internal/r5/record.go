package r5

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
)

// Result keeps local rejection, peer Busy, timeout and other outcomes distinct.
type Result uint8

const (
	ResultOK Result = iota
	ResultReject
	ResultBusy
	ResultTimeout
	ResultStatus
	ResultError
	ResultWrong
)

// Phase is an alias so Event.Phase remains a plain uint8 in the event schema.
type Phase = uint8

const (
	PhaseWarmup  Phase = 1
	PhaseMeasure Phase = 2
)

type Kind uint8

const (
	KindOffer Kind = iota + 1
	KindAdmission
	KindHandler
	KindReply
	KindCompletion
	KindDisconnect
)

const (
	eventHeaderSize = 16
	eventRecordSize = 64
	eventVersion    = 1
	eventMagic      = "NETAR5EV"
	recorderClosed  = uint64(1) << 63
)

// Event is encoded explicitly, in declaration order, as 64 little-endian bytes.
// MonoNS is local to the emitting process; it is not a shared host clock.
type Event struct {
	ID         uint64
	Session    uint32
	Phase      uint8
	Direction  uint8
	Kind       Kind
	Result     Result
	Connection uint64
	Sequence   uint32
	Bytes      uint32
	MonoNS     int64
	WallNS     int64
	PlanNS     int64
	Aux        int64
}

// RecorderStats counts unsuccessful Try calls and records lost to writer errors
// as Dropped. Recorded counts only completely successful record writes. Live
// snapshots are not transactional while recording. After Close, Attempted is
// reconciled from the terminal counters, including rejected post-close calls.
type RecorderStats struct {
	Attempted      uint64 `json:"attempted"`
	Recorded       uint64 `json:"recorded"`
	Dropped        uint64 `json:"dropped"`
	WriteErrors    uint64 `json:"write_errors"`
	QueueHighWater uint64 `json:"queue_high_water"`
}

// Recorder has a capacity-bounded queue and one writer goroutine. It retains no
// per-ID state and never closes the supplied writer. Do not copy a Recorder.
type Recorder struct {
	queue chan Event
	stop  chan struct{}
	done  chan struct{}

	// The high bit closes admission; the low bits count Try calls that may
	// still send. The final producer closes stop, never the data channel.
	state atomic.Uint64

	attempted atomic.Uint64
	recorded  atomic.Uint64
	dropped   atomic.Uint64
	writeErrs atomic.Uint64
	highWater atomic.Uint64
	closeErr  error // written by the writer, read only after done closes
}

// NewRecorder writes the stream header in its writer goroutine before returning.
// Capacity must be positive. Header failures are returned here; later failures
// are returned consistently by Close. A blocking Writer can block construction
// or Close, but cannot block Try.
func NewRecorder(w io.Writer, capacity int) (*Recorder, error) {
	if w == nil {
		return nil, errors.New("r5 recorder: nil writer")
	}
	if capacity <= 0 {
		return nil, errors.New("r5 recorder: capacity must be positive")
	}
	r := &Recorder{
		queue: make(chan Event, capacity),
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
	}
	ready := make(chan error, 1)
	go r.writeLoop(w, ready)
	if err := <-ready; err != nil {
		<-r.done
		return nil, err
	}
	return r, nil
}

// Try offers a value without waiting for queue space or doing I/O. False means
// the recorder is closed or its bounded queue is full. Concurrent producers are
// supported, including calls from Handler callbacks and races with Close.
func (r *Recorder) Try(e Event) bool {
	r.attempted.Add(1)
	for {
		state := r.state.Load()
		if state&recorderClosed != 0 {
			r.dropped.Add(1)
			return false
		}
		if r.state.CompareAndSwap(state, state+1) {
			break
		}
	}

	accepted := false
	select {
	case r.queue <- e:
		accepted = true
		// This is the largest observed buffered occupancy (not the record
		// already being written). A consumer may already have removed it.
		depth := uint64(len(r.queue))
		for old := r.highWater.Load(); depth > old; old = r.highWater.Load() {
			if r.highWater.CompareAndSwap(old, depth) {
				break
			}
		}
	default:
		r.dropped.Add(1)
	}
	if r.state.Add(^uint64(0)) == recorderClosed {
		close(r.stop)
	}
	return accepted
}

// Close closes admission and waits for every accepted event to be written or
// explicitly counted as dropped. It is idempotent and safe to call concurrently.
// After any write failure the stream is invalid: remaining events are drained
// and counted as dropped rather than appended after a possibly partial record.
func (r *Recorder) Close() error {
	if r.state.Or(recorderClosed) == 0 {
		close(r.stop)
	}
	<-r.done
	return r.closeErr
}

func (r *Recorder) Stats() RecorderStats {
	s := RecorderStats{
		Attempted:      r.attempted.Load(),
		Recorded:       r.recorded.Load(),
		Dropped:        r.dropped.Load(),
		WriteErrors:    r.writeErrs.Load(),
		QueueHighWater: r.highWater.Load(),
	}
	select {
	case <-r.done:
		// Recorded is now final. Read Dropped once so a concurrent rejected
		// post-close Try cannot tear the reconciled snapshot. An in-flight
		// rejection becomes visible when its Dropped increment completes.
		s.Recorded = r.recorded.Load()
		s.Dropped = r.dropped.Load()
		s.Attempted = s.Recorded + s.Dropped
		s.WriteErrors = r.writeErrs.Load()
		s.QueueHighWater = r.highWater.Load()
	default:
	}
	return s
}

func (r *Recorder) writeLoop(w io.Writer, ready chan<- error) {
	defer close(r.done)
	var header [eventHeaderSize]byte
	copy(header[:8], eventMagic)
	binary.LittleEndian.PutUint32(header[8:12], eventVersion)
	binary.LittleEndian.PutUint32(header[12:16], eventRecordSize)
	if err := writeEventBytes(w, header[:]); err != nil {
		r.closeErr = fmt.Errorf("r5 recorder header: %w", err)
		r.writeErrs.Add(1)
		ready <- r.closeErr
		return
	}
	ready <- nil

	var buf [eventRecordSize]byte
	write := func(e Event) {
		if r.closeErr != nil {
			r.dropped.Add(1)
			return
		}
		encodeEvent(buf[:], e)
		if err := writeEventBytes(w, buf[:]); err != nil {
			r.closeErr = fmt.Errorf("r5 recorder event: %w", err)
			r.writeErrs.Add(1)
			r.dropped.Add(1)
			return
		}
		r.recorded.Add(1)
	}
	for {
		select {
		case e := <-r.queue:
			write(e)
		case <-r.stop:
			// stop is closed only after admission closes and every producer
			// has finished its send. An empty queue is now final.
			for {
				select {
				case e := <-r.queue:
					write(e)
				default:
					return
				}
			}
		}
	}
}

// writeEventBytes accepts progressing short writes, but treats no progress,
// invalid counts and any writer error as a failure. It never silently drops a
// suffix, and never retries a write that reported an error.
func writeEventBytes(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if n < 0 || n > len(p) {
			return errors.New("invalid writer count")
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

func encodeEvent(b []byte, e Event) {
	binary.LittleEndian.PutUint64(b[0:8], e.ID)
	binary.LittleEndian.PutUint32(b[8:12], e.Session)
	b[12], b[13], b[14], b[15] = e.Phase, e.Direction, byte(e.Kind), byte(e.Result)
	binary.LittleEndian.PutUint64(b[16:24], e.Connection)
	binary.LittleEndian.PutUint32(b[24:28], e.Sequence)
	binary.LittleEndian.PutUint32(b[28:32], e.Bytes)
	binary.LittleEndian.PutUint64(b[32:40], uint64(e.MonoNS))
	binary.LittleEndian.PutUint64(b[40:48], uint64(e.WallNS))
	binary.LittleEndian.PutUint64(b[48:56], uint64(e.PlanNS))
	binary.LittleEndian.PutUint64(b[56:64], uint64(e.Aux))
}

// EventReader reads one fixed-size event at a time without retaining history.
type EventReader struct {
	r   io.Reader
	err error // terminal: a truncated record must not become clean EOF on retry
}

func NewEventReader(r io.Reader) (*EventReader, error) {
	if r == nil {
		return nil, errors.New("r5 event reader: nil reader")
	}
	var header [eventHeaderSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, fmt.Errorf("r5 event header: %w", err)
	}
	if string(header[:8]) != eventMagic {
		return nil, errors.New("r5 event header: invalid magic")
	}
	if v := binary.LittleEndian.Uint32(header[8:12]); v != eventVersion {
		return nil, fmt.Errorf("r5 event header: unsupported version %d", v)
	}
	if size := binary.LittleEndian.Uint32(header[12:16]); size != eventRecordSize {
		return nil, fmt.Errorf("r5 event header: invalid record size %d", size)
	}
	return &EventReader{r: r}, nil
}

// Next returns io.EOF only when no bytes remain at an event boundary. A partial
// event returns io.ErrUnexpectedEOF; callers must not treat it as clean EOF.
func (r *EventReader) Next() (Event, error) {
	if r.err != nil {
		return Event{}, r.err
	}
	var b [eventRecordSize]byte
	if _, err := io.ReadFull(r.r, b[:]); err != nil {
		r.err = err
		return Event{}, err
	}
	return Event{
		ID:         binary.LittleEndian.Uint64(b[0:8]),
		Session:    binary.LittleEndian.Uint32(b[8:12]),
		Phase:      b[12],
		Direction:  b[13],
		Kind:       Kind(b[14]),
		Result:     Result(b[15]),
		Connection: binary.LittleEndian.Uint64(b[16:24]),
		Sequence:   binary.LittleEndian.Uint32(b[24:28]),
		Bytes:      binary.LittleEndian.Uint32(b[28:32]),
		MonoNS:     int64(binary.LittleEndian.Uint64(b[32:40])),
		WallNS:     int64(binary.LittleEndian.Uint64(b[40:48])),
		PlanNS:     int64(binary.LittleEndian.Uint64(b[48:56])),
		Aux:        int64(binary.LittleEndian.Uint64(b[56:64])),
	}, nil
}
