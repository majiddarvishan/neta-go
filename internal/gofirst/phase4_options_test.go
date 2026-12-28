package gofirst

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// Rows 416, 418, 419: every public receiver, both modes and both wire
// versions use the same per-request inclusive-header accounting contract.
func TestPhase4OptionsLimitsMatrix(t *testing.T) {
	for _, version := range []ProtocolVersion{ProtocolV1, ProtocolV2} {
		for _, receiver := range []string{"Client", "Connection", "Server"} {
			for _, async := range []bool{false, true} {
				t.Run(fmt.Sprintf("V%d/%s/async=%v", version, receiver, async), func(t *testing.T) {
					r := phase4OptionsNew(t, receiver, version, SessionConfig{}, OwnerLimits{})
					for _, limit := range []int{-1, 1, 9, 4096, wire.MaxBodySize} {
						for _, empty := range []bool{true, false} {
							t.Run(fmt.Sprintf("cap=%d/empty=%v", limit, empty), func(t *testing.T) {
								var opts []RequestOption
								max := wire.MaxBodySize
								if limit >= 0 {
									max = limit
									opts = []RequestOption{WithMaxResponseBytes(limit)}
								}
								c := r.start(t, context.Background(), async, opts...)
								f := r.frame(t)
								r.credits(t, int64(max+wire.HeaderSize), 1)
								n := max
								if empty {
									n = 0
								}
								payload := bytes.Repeat([]byte{0xa7}, n)
								r.reply(t, f.Header.Sequence, payload)
								got := phase4OptionsGet(t, c)
								if got.err != nil || !bytes.Equal(got.response.Payload, payload) {
									t.Fatalf("response len=%d error=%v", len(got.response.Payload), got.err)
								}
								r.empty(t)
							})
						}
					}
					// Two independent reservations coexist on precisely the same generation.
					first := r.start(t, context.Background(), async, WithMaxResponseBytes(9))
					a := r.frame(t)
					second := r.start(t, context.Background(), async, WithMaxResponseBytes(4096))
					b := r.frame(t)
					r.credits(t, 19+4106, 2)
					r.reply(t, a.Header.Sequence, make([]byte, 10))
					gotFirst := phase4OptionsGet(t, first)
					phase4OptionsError(t, gotFirst.err, ErrResponseTooLarge, Unknown)
					phase3InboundAwait(t, r.registry, r.stats, func(s Stats) bool { return s.ResponseBytes == 4106 })
					r.credits(t, 4106, 1)
					r.reply(t, b.Header.Sequence, make([]byte, 4096))
					if got := phase4OptionsGet(t, second); got.err != nil {
						t.Fatal(got.err)
					}
					r.empty(t)
					c := r.start(t, context.Background(), async)
					f := r.frame(t)
					r.credits(t, wire.MaxFrameSize, 1)
					r.reply(t, f.Header.Sequence, nil)
					if got := phase4OptionsGet(t, c); got.err != nil {
						t.Fatal(got.err)
					}
					r.empty(t)
				})
			}
		}
	}
}

// Rows 417, 418, 419, 421, 424. A succeeding exact-cap request after
// every rejection also demonstrates that the prior capacity remains usable.
func TestPhase4OptionsLocalRejections(t *testing.T) {
	for _, version := range []ProtocolVersion{ProtocolV1, ProtocolV2} {
		for _, receiver := range []string{"Client", "Connection", "Server"} {
			for _, async := range []bool{false, true} {
				t.Run(fmt.Sprintf("V%d/%s/async=%v", version, receiver, async), func(t *testing.T) {
					r := phase4OptionsNew(t, receiver, version, SessionConfig{}, OwnerLimits{})
					invalid := [][]RequestOption{
						{WithMaxResponseBytes(9), WithMaxResponseBytes(9)},
						{WithMaxResponseBytes(9), WithMaxResponseBytes(4096)},
						{WithMaxResponseBytes(4096), WithMaxResponseBytes(9)},
						{WithMaxResponseBytes(1), WithMaxResponseBytes(9), WithMaxResponseBytes(4096)},
						{WithMaxResponseBytes(0)}, {WithMaxResponseBytes(wire.MaxFrameSize + 1)},
					}
					for n := wire.MaxBodySize + 1; n <= wire.MaxFrameSize; n++ {
						invalid = append(invalid, []RequestOption{WithMaxResponseBytes(n)})
					}
					for i, opts := range invalid {
						t.Run(fmt.Sprintf("invalid=%d", i), func(t *testing.T) {
							r.reject(t, context.Background(), async, ErrInvalidArgument, opts...)
							c := r.start(t, context.Background(), async, WithMaxResponseBytes(1))
							f := r.frame(t)
							r.credits(t, 11, 1)
							r.reply(t, f.Header.Sequence, []byte{1})
							if got := phase4OptionsGet(t, c); got.err != nil {
								t.Fatal(got.err)
							}
							r.empty(t)
						})
					}
					canceled, cancel := context.WithCancel(context.Background())
					cancel()
					r.reject(t, canceled, async, context.Canceled, WithMaxResponseBytes(1))
					expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
					defer stop()
					r.reject(t, expired, async, context.DeadlineExceeded, WithMaxResponseBytes(1))
				})
			}
		}
	}
}

// Rows 407 and 421: exhaust each byte budget independently, with all
// other dimensions ample; rejection must not change the existing reservation.
func TestPhase4OptionsIndependentCapacity(t *testing.T) {
	for _, receiver := range []string{"Client", "Connection", "Server"} {
		for _, async := range []bool{false, true} {
			for _, level := range []string{"SessionExplicit", "OwnerExplicit", "SessionDefault", "OwnerDefault"} {
				t.Run(fmt.Sprintf("%s/async=%v/%s", receiver, async, level), func(t *testing.T) {
					credit := int64(19)
					opts := []RequestOption{WithMaxResponseBytes(9)}
					if level == "SessionDefault" || level == "OwnerDefault" {
						credit = wire.MaxFrameSize
						opts = nil
					}
					session := SessionConfig{ResponseBytes: 1 << 22}
					owner := OwnerLimits{ResponseBytes: 1 << 22}
					if level == "SessionExplicit" || level == "SessionDefault" {
						session.ResponseBytes = credit
					} else {
						owner.ResponseBytes = credit
					}
					r := phase4OptionsNew(t, receiver, ProtocolV2, session, owner)
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					first := r.start(t, ctx, async, opts...)
					f := r.frame(t)
					r.credits(t, credit, 1)
					var calls atomic.Int32
					_, err := r.request(context.Background(), async, func(Response, error) { calls.Add(1) }, WithMaxResponseBytes(1))
					phase4OptionsError(t, err, ErrCapacity, NotSent)
					r.credits(t, credit, 1)
					if calls.Load() != 0 {
						t.Fatal("rejected callback")
					}
					cancel()
					got := phase4OptionsGet(t, first)
					phase4OptionsError(t, got.err, context.Canceled, Unknown)
					r.empty(t)
					// A late response cannot release the old reservation a second time.
					r.reply(t, f.Header.Sequence, nil)
					next := r.start(t, context.Background(), async, opts...)
					nf := r.frame(t)
					if nf.Header.Sequence == f.Header.Sequence {
						t.Fatal("unexpected replay")
					}
					r.credits(t, credit, 1)
					r.reply(t, nf.Header.Sequence, make([]byte, 9))
					if got := phase4OptionsGet(t, next); got.err != nil {
						t.Fatal(got.err)
					}
					r.empty(t)
				})
			}
		}
	}
}

// Rows 407, 422: valid frames larger than the local cap are discarded in
// bounded chunks. A following request/response is a deterministic reader barrier.
func TestPhase4OptionsOversizeAndSettledCancellation(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, settled := range []string{"none", "canceled", "expired"} {
			t.Run(fmt.Sprintf("async=%v/%s", async, settled), func(t *testing.T) {
				r := phase4OptionsNew(t, "Client", ProtocolV2, SessionConfig{}, OwnerLimits{})
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if settled == "expired" {
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(context.Background(), 200*time.Millisecond)
					defer stop()
				}
				c := r.start(t, ctx, async, WithMaxResponseBytes(4096))
				f := r.frame(t)
				var got phase4OptionsResult
				if settled != "none" {
					if settled == "canceled" {
						cancel()
					}
					got = phase4OptionsGet(t, c)
					cause := context.Canceled
					if settled == "expired" {
						cause = context.DeadlineExceeded
					}
					phase4OptionsError(t, got.err, cause, Unknown)
				}
				r.observed.largestRead.Store(0)
				r.observed.measureRead.Store(true)
				r.reply(t, f.Header.Sequence, make([]byte, 4097))
				if settled == "none" {
					got = phase4OptionsGet(t, c)
					phase4OptionsError(t, got.err, ErrResponseTooLarge, Unknown)
				}
				r.empty(t)
				next := r.start(t, context.Background(), async, WithMaxResponseBytes(4096))
				nf := r.frame(t)
				if nf.Header.Sequence == f.Header.Sequence {
					t.Fatal("request replayed")
				}
				r.reply(t, nf.Header.Sequence, make([]byte, 4096))
				v := phase4OptionsGet(t, next)
				if v.err != nil || len(v.response.Payload) != 4096 {
					t.Fatalf("next result %+v", v)
				}
				r.empty(t)
				if n := r.observed.largestRead.Load(); n > 4096 {
					t.Fatalf("discard used %d-byte read", n)
				}
				if c.calls.Load() != 1 {
					t.Fatalf("settled result changed: calls=%d", c.calls.Load())
				}
				if r.stats().ActiveSessions != 1 {
					t.Fatal("size error closed connection")
				}
			})
		}
	}
}

// Row 407: after reading the header the reservation shrinks immediately,
// before the body is available; held Async delivery retains only actual bytes.
func TestPhase4OptionsReservationShrinksAtHeader(t *testing.T) {
	for _, async := range []bool{false, true} {
		t.Run(fmt.Sprint(async), func(t *testing.T) {
			r := phase4OptionsNew(t, "Client", ProtocolV2, SessionConfig{}, OwnerLimits{})
			c := r.start(t, context.Background(), async)
			f := r.frame(t)
			r.credits(t, wire.MaxFrameSize, 1)
			b, err := wire.EncodeStreamResponse(f.Header.Sequence, wire.StatusOK, []byte("abc"))
			if err != nil {
				t.Fatal(err)
			}
			phase3InboundWrite(t, r.peer, b[:wire.HeaderSize])
			// net.Pipe lets header write return before accounting; obtain its explicit
			// runtime signal by writing the first body byte (reader is now in ReadFull).
			phase3InboundWrite(t, r.peer, b[wire.HeaderSize:wire.HeaderSize+1])
			r.credits(t, 13, 1)
			phase3InboundWrite(t, r.peer, b[wire.HeaderSize+1:])
			if got := phase4OptionsGet(t, c); got.err != nil {
				t.Fatal(got.err)
			}
			r.empty(t)
		})
	}
}

// Row 407: while an Async consumer is running, only the actual frame size
// remains reserved; return releases it exactly once at both accounting levels.
func TestPhase4OptionsAsyncConsumerCredit(t *testing.T) {
	r := phase4OptionsNew(t, "Client", ProtocolV2, SessionConfig{}, OwnerLimits{})
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var calls atomic.Int32
	_, err := r.request(context.Background(), true, func(response Response, err error) {
		calls.Add(1)
		close(entered)
		<-release
	}, WithMaxResponseBytes(4096))
	if err != nil {
		t.Fatal(err)
	}
	f := r.frame(t)
	r.credits(t, 4106, 1)
	r.reply(t, f.Header.Sequence, []byte("abc"))
	phase2Receive(t, entered)
	r.credits(t, 13, 0)
	for _, s := range []Stats{r.stats(), r.conn.Stats()} {
		if s.AsyncSlots != 1 {
			t.Fatalf("consumer slot %+v", s)
		}
	}
	unblock()
	r.empty(t)
	if calls.Load() != 1 {
		t.Fatal("duplicate callback")
	}
}

// Row 421: destination absence is receiver-specific; an old Connection is
// closed, whereas an owner with no selected destination is not connected.
func TestPhase4OptionsMissingDestination(t *testing.T) {
	for _, receiver := range []string{"Client", "Connection", "Server"} {
		for _, async := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/async=%v", receiver, async), func(t *testing.T) {
				r := phase4OptionsNew(t, receiver, ProtocolV2, SessionConfig{}, OwnerLimits{})
				r.conn.Close()
				phase3InboundAwait(t, r.registry, r.stats, func(s Stats) bool { return s.ActiveSessions == 0 })
				var calls atomic.Int32
				_, err := r.request(context.Background(), async, func(Response, error) { calls.Add(1) }, WithMaxResponseBytes(1))
				cause := ErrNotConnected
				if receiver == "Connection" {
					cause = ErrClosed
				}
				phase4OptionsError(t, err, cause, NotSent)
				r.credits(t, 0, 0)
				if calls.Load() != 0 {
					t.Fatal("missing destination invoked completion")
				}
			})
		}
	}
}

// Row 421: accepted queued cancellation is a completion, never a direct
// admission error. The blocked one-way writer proves the request stayed queued.
func TestPhase4OptionsAcceptedQueuedCancellation(t *testing.T) {
	for _, receiver := range []string{"Client", "Connection", "Server"} {
		t.Run(receiver, func(t *testing.T) {
			role := "client"
			if receiver == "Server" {
				role = "server"
			}
			client, server, registry, conn, release := phase3OutputPair(t, role, SessionConfig{}, OwnerLimits{})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan error, 2)
			var calls atomic.Int32
			done := func(_ Response, err error) { calls.Add(1); result <- err }
			var err error
			switch receiver {
			case "Client":
				err = client.RequestAsync(ctx, []byte("queued"), done, WithMaxResponseBytes(9))
			case "Connection":
				err = conn.RequestAsync(ctx, []byte("queued"), done, WithMaxResponseBytes(9))
			case "Server":
				err = server.RequestAsync(ctx, "output", []byte("queued"), done, WithMaxResponseBytes(9))
			}
			if err != nil {
				t.Fatalf("direct error after acceptance: %v", err)
			}
			cancel()
			phase4OptionsError(t, phase2Receive(t, result), context.Canceled, NotSent)
			stats := client.Stats
			if role == "server" {
				stats = server.Stats
			}
			phase3InboundAwait(t, registry, stats, func(s Stats) bool { return s.Pending == 0 && s.AsyncSlots == 0 && s.ResponseBytes == 0 })
			for _, s := range []Stats{stats(), conn.Stats()} {
				if s.Pending != 0 || s.ResponseBytes != 0 || s.AsyncSlots != 0 {
					t.Fatalf("queued cancellation leaked %+v", s)
				}
			}
			release()
			phase3InboundAwait(t, registry, stats, func(s Stats) bool { return s.ApplicationBytes == 0 })
			if calls.Load() != 1 {
				t.Fatalf("completion count %d", calls.Load())
			}
		})
	}
}

// Row 424: deterministic cancellation on either side of the final admission
// check, plus a true race. Direct rejection and completion are mutually exclusive.
func TestPhase4OptionsAdmissionCancellation(t *testing.T) {
	for _, receiver := range []string{"Client", "Connection", "Server"} {
		t.Run(receiver, func(t *testing.T) {
			for i := 0; i < 24; i++ {
				r := phase4OptionsNew(t, receiver, ProtocolV2, SessionConfig{}, OwnerLimits{})
				ctx, cancel := context.WithCancel(context.Background())
				drained := make(chan struct{})
				go func() { _, _ = io.Copy(io.Discard, r.peer); close(drained) }()
				var calls atomic.Int32
				result := make(chan error, 2)
				start := make(chan struct{})
				canceled := make(chan struct{})
				go func() { <-start; cancel(); close(canceled) }()
				close(start)
				_, err := r.request(ctx, true, func(_ Response, err error) { calls.Add(1); result <- err }, WithMaxResponseBytes(1))
				<-canceled
				if err != nil {
					phase4OptionsError(t, err, context.Canceled, NotSent)
				} else {
					got := phase2Receive(t, result)
					var re *RequestError
					if !errors.As(got, &re) || !errors.Is(got, context.Canceled) || (re.SendState != NotSent && re.SendState != Unknown) {
						t.Fatalf("accepted cancellation: %v", got)
					}
				}
				r.empty(t)
				_ = r.peer.Close()
				<-drained
				want := int32(1)
				if err != nil {
					want = 0
				}
				if calls.Load() != want {
					t.Fatalf("direct error=%v callback count=%d", err, calls.Load())
				}
			}
		})
	}
}
