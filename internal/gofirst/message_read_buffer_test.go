package gofirst

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

type messageBufferScript struct {
	net.Conn
	data          []byte
	chunk, calls  int
	largest       int
	terminal      error
	terminalReads int
}

func (s *messageBufferScript) Read(p []byte) (int, error) {
	s.calls++
	s.largest = max(s.largest, len(p))
	if len(s.data) == 0 {
		s.terminalReads++
		return 0, s.terminal
	}
	n := len(p)
	if s.chunk != 0 {
		n = min(n, s.chunk)
	}
	n = copy(p[:n], s.data)
	s.data = s.data[n:]
	if len(s.data) == 0 {
		return n, s.terminal
	}
	return n, nil
}

func TestMessageReadBufferCoalescesWithoutLosingTerminalData(t *testing.T) {
	for _, chunk := range []int{0, 7} {
		for _, ending := range []error{io.EOF, io.ErrUnexpectedEOF} {
			t.Run(fmt.Sprintf("chunk=%d/ending=%v", chunk, ending), func(t *testing.T) {
				payload := bytes.Repeat([]byte{0x5a}, 1024)
				var all []byte
				for seq := uint32(1); seq <= 64; seq++ {
					frame, err := wire.EncodeStreamRequest(seq, payload)
					if err != nil {
						t.Fatal(err)
					}
					all = append(all, frame...)
				}
				source := &messageBufferScript{data: all, chunk: chunk, terminal: ending}
				reader := newMessageReadConn(source)
				for seq := uint32(1); seq <= 64; seq++ {
					var header [wire.HeaderSize]byte
					if _, err := io.ReadFull(reader, header[:1]); err != nil {
						t.Fatal(err)
					}
					if reader.frameStarted().IsZero() {
						t.Fatal("missing first-byte observation")
					}
					if _, err := io.ReadFull(reader, header[1:]); err != nil {
						t.Fatal(err)
					}
					h, err := wire.ParseHeader(header[:])
					if err != nil || h.Sequence != seq {
						t.Fatalf("header=%+v err=%v", h, err)
					}
					body := make([]byte, len(payload))
					if _, err := io.ReadFull(reader, body); err != nil || !bytes.Equal(body, payload) {
						t.Fatalf("body changed or terminal error lost data: %v", err)
					}
				}
				if source.largest != messageReadBufferSize || reader.reader.Size() != messageReadBufferSize {
					t.Fatalf("unbounded read-ahead: largest=%d size=%d", source.largest, reader.reader.Size())
				}
				if chunk == 0 && source.calls > (len(all)+messageReadBufferSize-1)/messageReadBufferSize {
					t.Fatalf("small frame reads were not coalesced: %d calls", source.calls)
				}
				var next [1]byte
				if _, err := io.ReadFull(reader, next[:]); !errors.Is(err, ending) {
					t.Fatalf("terminal error=%v want=%v", err, ending)
				}
				if source.terminalReads != 0 {
					t.Fatal("buffer did not preserve the terminal error returned with bytes")
				}
			})
		}
	}
}

func TestMessageReadBufferPreservesArrivalUntilNextFill(t *testing.T) {
	source := &messageBufferScript{data: bytes.Repeat([]byte{1}, messageReadBufferSize+1), terminal: io.EOF}
	reader := newMessageReadConn(source)
	var one [1]byte
	if _, err := io.ReadFull(reader, one[:]); err != nil {
		t.Fatal(err)
	}
	first := reader.frameStarted()
	for i := 1; i < messageReadBufferSize; i++ {
		if _, err := io.ReadFull(reader, one[:]); err != nil {
			t.Fatal(err)
		}
		if !reader.frameStarted().Equal(first) {
			t.Fatal("consuming prefetched bytes restarted arrival time")
		}
	}
	if source.calls != 1 {
		t.Fatalf("buffered reads touched the socket %d times", source.calls)
	}
	if _, err := io.ReadFull(reader, one[:]); err != nil {
		t.Fatal(err)
	}
	if source.calls != 2 || !reader.frameStarted().After(first) {
		t.Fatal("next fill did not record its own observation")
	}
	if _, err := io.ReadFull(reader, one[:]); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}

type messageBufferObservedConn struct {
	net.Conn
	armed     atomic.Bool
	reads     atomic.Int32
	largest   atomic.Int32
	deadlines chan time.Time
}

func (c *messageBufferObservedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.armed.Load() {
		c.reads.Add(1)
		for old := c.largest.Load(); int32(len(p)) > old; old = c.largest.Load() {
			if c.largest.CompareAndSwap(old, int32(len(p))) {
				break
			}
		}
	}
	return n, err
}

func (c *messageBufferObservedConn) SetReadDeadline(deadline time.Time) error {
	if !deadline.IsZero() && c.armed.Load() && c.deadlines != nil {
		c.deadlines <- deadline
	}
	return c.Conn.SetReadDeadline(deadline)
}

func TestMessageReaderCoalescedFramesKeepApplicationOwnership(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role, func(t *testing.T) {
			var observed *messageBufferObservedConn
			r := phase5New(t, role, phase5Config{wrap: func(c net.Conn) net.Conn {
				observed = &messageBufferObservedConn{Conn: c}
				return observed
			}})
			peer, conn := r.open(t, "buffered-owner")
			observed.armed.Store(true)
			var retained [][]byte
			for batch := 0; batch < 2; batch++ {
				var frames []byte
				for i := 0; i < 4; i++ {
					seq := uint32(batch*4 + i + 1)
					frame, err := wire.EncodeStreamRequest(seq, bytes.Repeat([]byte{byte(seq)}, 127))
					if err != nil {
						t.Fatal(err)
					}
					frames = append(frames, frame...)
				}
				phase3InboundWrite(t, peer, frames)
				for i := 0; i < 4; i++ {
					req := phase2Receive(t, r.incoming)
					if req.Sequence != uint32(batch*4+i+1) {
						t.Fatalf("request order changed: %d", req.Sequence)
					}
					retained = append(retained, req.Payload)
				}
			}
			if observed.reads.Load() != 2 || observed.largest.Load() != messageReadBufferSize {
				t.Fatalf("frame/header/body reads not coalesced: calls=%d largest=%d", observed.reads.Load(), observed.largest.Load())
			}
			conn.Close()
			phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.readers == 0 && r.registry.messages.used.ApplicationBytes == 0 })
			for i, payload := range retained {
				if !bytes.Equal(payload, bytes.Repeat([]byte{byte(i + 1)}, 127)) {
					t.Fatalf("payload %d aliased transport storage", i)
				}
			}
		})
	}
}

func TestMessageReaderPrefetchedPartialFrameKeepsAbsoluteDeadline(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, prefix := range []int{3, wire.HeaderSize + 1} {
			t.Run(fmt.Sprintf("%s/prefix=%d", role, prefix), func(t *testing.T) {
				assembly := 80 * time.Millisecond
				var observed *messageBufferObservedConn
				r := phase5New(t, role, phase5Config{session: SessionConfig{FrameAssemblyTimeout: &assembly}, wrap: func(c net.Conn) net.Conn {
					observed = &messageBufferObservedConn{Conn: c, deadlines: make(chan time.Time, 8)}
					return observed
				}})
				peer, conn := r.open(t, "buffered-timeout")
				observed.armed.Store(true)
				probe, _ := wire.EncodeEnquireLinkRequest(91)
				partial, _ := wire.EncodeStreamRequest(92, bytes.Repeat([]byte{2}, 30))
				phase3InboundWrite(t, peer, append(probe, partial[:prefix]...))
				first, second := phase2Receive(t, observed.deadlines), phase2Receive(t, observed.deadlines)
				if !first.Equal(second) {
					t.Fatalf("prefetched partial frame extended assembly: first=%v second=%v", first, second)
				}
				response := phase3ReadWire(t, peer)
				if response.Header.Command != wire.CommandEnquireLinkResponse || response.Header.Sequence != 91 {
					t.Fatalf("complete prefetched control was lost: %+v", response.Header)
				}
				phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.active == 0 && r.registry.readers == 0 && r.registry.writers == 0 })
				var timeout net.Error
				if !errors.As(conn.Stats().LastCloseCause, &timeout) || !timeout.Timeout() {
					t.Fatalf("partial frame cause=%v", conn.Stats().LastCloseCause)
				}
				phase3AssertNoCredits(t, conn.Stats())
				phase3AssertNoCredits(t, r.stats())
				phase5NoValue(t, r.incoming)
			})
		}
	}
}

func TestMessageReaderDiscardPreservesFollowingResponseAndControl(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role, func(t *testing.T) {
			r := phase5New(t, role, phase5Config{})
			peer, conn := r.open(t, "buffered-discard")
			type outcome struct {
				index    int
				response Response
				err      error
			}
			results := make(chan outcome, 4)
			for i := 0; i < 2; i++ {
				if err := conn.RequestAsync(context.Background(), []byte{byte(i)}, func(response Response, err error) {
					results <- outcome{i, response, err}
				}, WithMaxResponseBytes(16)); err != nil {
					t.Fatal(err)
				}
			}
			first, second := phase3ReadWire(t, peer), phase3ReadWire(t, peer)
			oversize, _ := wire.EncodeStreamResponse(first.Header.Sequence, wire.StatusOK, bytes.Repeat([]byte{3}, 2*messageReadBufferSize+13))
			late, _ := wire.EncodeStreamResponse(0xfffffff0, wire.StatusOK, bytes.Repeat([]byte{4}, 2*messageReadBufferSize+17))
			good, _ := wire.EncodeStreamResponse(second.Header.Sequence, wire.StatusOK, []byte("owned"))
			probe, _ := wire.EncodeEnquireLinkRequest(99)
			frames := append(append(append(oversize, late...), good...), probe...)
			phase3InboundWrite(t, peer, frames)
			var outcomes [2]outcome
			for i := 0; i < 2; i++ {
				x := phase2Receive(t, results)
				outcomes[x.index] = x
			}
			phase4OptionsError(t, outcomes[0].err, ErrResponseTooLarge, Unknown)
			if outcomes[1].err != nil || string(outcomes[1].response.Payload) != "owned" {
				t.Fatalf("following response corrupted: %+v", outcomes[1])
			}
			response := phase3ReadWire(t, peer)
			if response.Header.Command != wire.CommandEnquireLinkResponse || response.Header.Sequence != 99 {
				t.Fatalf("control after discarded bodies was lost: %+v", response.Header)
			}
			phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.messages.used.AsyncSlots == 0 })
			if conn.Stats().LateResponses != 1 || conn.Stats().ResponseTooLarge != 1 {
				t.Fatalf("discard classification changed: %+v", conn.Stats())
			}
			phase3AssertNoCredits(t, conn.Stats())
			phase3AssertNoCredits(t, r.stats())
			phase5NoValue(t, results)
		})
	}
}
