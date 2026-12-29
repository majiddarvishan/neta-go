# پیوست بازتولید GF-IMPL-AUDIT — ۲۰۲۶-۱۲-۲۹

[گزارش، نتایج و دامنهٔ تفسیر](NETA_GO_GF_IMPL_AUDIT_2026-12-29.md) · `fe0f7730777b33e6686a3fced6d715bc0a98dd3e`

این چهار فایل فقط برای بازتولید ممیزی‌اند. در ریشهٔ همین نسخه، فرمان زیر متن‌ها را در یک پوشهٔ محلی تازه استخراج و با `go test -overlay` به تست‌های موجود اضافه می‌کند. فایل واقعی بسته یا دادهٔ اجرای قبلی را تغییر نمی‌دهد. قبل از اجرا متن آزمون‌ها را بررسی کنید. موارد شکست، ادعای رفتار مطلوب را می‌سنجند؛ روی این نسخه خروجی غیرصفر انتظار می‌رود. تست‌های حساس به ترتیب اجرا ممکن است در بعضی تکرارها موفق باشند. ساعت و همتای آزمایشی، آزمون بار یا زیرساخت واقعی نیستند.

```bash
python3 -I - <<'PY'
import hashlib, json, pathlib, re, subprocess, tempfile
root = pathlib.Path.cwd()
source = root / '.codex/archive/rev-2026-12/NETA_GO_GF_IMPL_AUDIT_PROBES_2026-12-29.md'
files = re.findall(r'(?ms)^### (\w+_test\.go) . ([a-f0-9]{64})\n\n```go\n(.*?)^```$', source.read_text())
assert len(files) == 4
(root / 'artifacts').mkdir(exist_ok=True)
d = pathlib.Path(tempfile.mkdtemp(dir=root / 'artifacts', prefix='_gf-replay-'))
replace = {}
for name, digest, body in files:
    assert hashlib.sha256(body.encode()).hexdigest() == digest
    virtual = root / 'internal/gofirst' / ('gf_' + name)
    assert not virtual.exists()
    (d / name).write_text(body)
    replace[str(virtual)] = str(d / name)
(d / 'overlay.json').write_text(json.dumps({'Replace': replace}))
print(d, flush=True)
with (d / 'results.jsonl').open('w') as log:
    result = subprocess.run(['go', 'test', '-race', '-overlay='+str(d/'overlay.json'), '-count=10', '-json', '-run', '^TestAuditD', './internal/gofirst'], stdout=log)
for line in (d / 'results.jsonl').read_text().splitlines():
    event = json.loads(line)
    if event['Action'] == 'fail':
        print('FAIL', event.get('Test', event['Package']))
raise SystemExit(result.returncode)
PY
```

## متن فایل‌ها و SHA-256

### audit_test.go · 4fe5ce7ff0209d47663c0f8e04d844f07b8e798201ef3ee006cf6e3db066fbe6

```go
package gofirst

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func TestAuditD022LocalUnbind(t *testing.T) {
	for _, mode := range []string{"ack", "cancel", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			clock := phase5NewClock()
			timeout := 5 * time.Second
			if mode == "timeout" {
				timeout = 100 * time.Millisecond
			}
			r := phase5New(t, "client", phase5Config{reconnect: ReconnectConfig{Enabled: true}, timing: clock.timing(), session: SessionConfig{UnbindTimeout: &timeout}})
			peer, conn := r.open(t, "local")
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- conn.Unbind(ctx) }()
			frame := phase3InboundFrame(t, peer)
			if frame.Header.Command != wire.CommandUnbindRequest {
				t.Fatal(frame.Header)
			}
			switch mode {
			case "cancel":
				cancel()
			case "ack":
				ack, _ := wire.EncodeUnbindResponse(frame.Header.Sequence)
				phase3InboundWrite(t, peer, ack)
			}
			err := phase2Receive(t, result)
			if mode == "cancel" && !errors.Is(err, context.Canceled) || mode == "ack" && err != nil || mode == "timeout" && !errors.Is(err, ErrRequestTimeout) {
				t.Fatalf("unexpected result %v", err)
			}
			r.registry.mu.Lock()
			n := r.registry.reconnects
			r.registry.mu.Unlock()
			if n != 0 {
				tick := phase2Receive(t, clock.ticks)
				close(tick.release)
				phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.dials == 1 })
				t.Fatalf("Unbind returned %v; unwanted ReconnectAttempts=%d", err, r.stats().ReconnectAttempts)
			}
		})
	}
}

func TestAuditD004NoRequestReplay(t *testing.T) {
	clock := phase5NewClock()
	r := phase5New(t, "client", phase5Config{reconnect: ReconnectConfig{Enabled: true}, timing: clock.timing()})
	peer, old := r.open(t, "first")
	result := make(chan error, 1)
	if err := r.client.RequestAsync(context.Background(), []byte("old"), func(_ Response, err error) { result <- err }); err != nil {
		t.Fatal(err)
	}
	f := phase3InboundFrame(t, peer)
	if f.Header.Command != wire.CommandStreamRequest || string(f.Body) != "old" {
		t.Fatal(f)
	}
	peer.Close()
	var re *RequestError
	if err := phase2Receive(t, result); !errors.As(err, &re) || re.SendState != Unknown {
		t.Fatal(err)
	}
	sock, fresh := net.Pipe()
	defer fresh.Close()
	fresh.SetDeadline(time.Now().Add(5 * time.Second))
	r.dials <- sock
	close(phase2Receive(t, clock.ticks).release)
	if err := phase2AnswerClient(fresh, version2, wire.BindBiDirectional); err != nil {
		t.Fatal(err)
	}
	if phase2Receive(t, r.bound).Info().ID == old.Info().ID {
		t.Fatal("same generation")
	}
	phase2AwaitRegistry(t, r.registry, func() bool { return r.registry.writers == 1 && r.registry.reconnects == 0 })
	if r.stats().Pending != 0 || r.stats().OutboundQueueFrames != 0 {
		t.Fatal(r.stats())
	}
	ping, _ := wire.EncodeEnquireLinkRequest(707)
	phase3InboundWrite(t, fresh, ping)
	if got := phase3InboundFrame(t, fresh); got.Header.Command != wire.CommandEnquireLinkResponse || got.Header.Sequence != 707 {
		t.Fatal(got)
	}
	if err := r.client.SendOneWay([]byte("new")); err != nil {
		t.Fatal(err)
	}
	if got := phase3InboundFrame(t, fresh); string(got.Body) != "new" {
		t.Fatal(got)
	}
}
```

### edges_test.go · ed3111c6cf894e4dde072298aaac9119b6a764ebda01105cc486aa61b861a979

```go
package gofirst

import (
	"context"
	"errors"
	"net"
	"runtime"
	"testing"
	"time"
)

func TestAuditD016Queued(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	for _, mode := range []string{"timeout", "cancel"} {
		for _, op := range []string{"sync", "async"} {
			t.Run(mode+"/"+op, func(t *testing.T) {
				limit := 10 * time.Millisecond
				if mode == "cancel" {
					limit = 5 * time.Second
				}
				h := phase3NewWriteHarness(t, SessionConfig{RequestTimeout: &limit})
				writing, returned := make(chan struct{}), make(chan struct{})
				first := true
				conn, _, peer := h.connect(t, func(raw net.Conn, b []byte) (int, error) {
					if first {
						first = false
						close(writing)
						defer close(returned)
					}
					return raw.Write(b)
				})
				peer.SetDeadline(time.Now().Add(5 * time.Second))
				if err := conn.SendOneWay([]byte("blocker")); err != nil {
					t.Fatal(err)
				}
				phase2Receive(t, writing)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				res := phase3StartWriteRequest(t, h.client, op == "async", ctx, []byte("stale"))
				entry, err := selectedEntry(conn.conn, false)
				if err != nil {
					t.Fatal(err)
				}
				phase5AwaitEntry(t, entry, func() bool { return len(entry.messages.out) == 1 })
				func() {
					entry.mu.Lock()
					defer entry.mu.Unlock()
					if len(entry.messages.deadlines) != 1 {
						t.Fatal("not queued")
					}
					deadline := entry.messages.deadlines[0].deadline
					if got := phase3ReadWire(t, peer); string(got.Body) != "blocker" {
						t.Fatal(got)
					}
					phase2Receive(t, returned)
					runtime.Gosched()
					if mode == "cancel" {
						cancel()
					} else {
						time.Sleep(time.Until(deadline) + time.Millisecond)
					}
					if mode == "timeout" && time.Now().Before(deadline) || mode == "cancel" && ctx.Err() == nil {
						t.Fatal("request still valid")
					}
				}()
				err = phase2Receive(t, res.result)
				var re *RequestError
				expected := ErrRequestTimeout
				if mode == "cancel" {
					expected = context.Canceled
				}
				if !errors.As(err, &re) || !errors.Is(err, expected) {
					t.Fatalf("unexpected result %v", err)
				}
				if err := conn.SendOneWay([]byte("fresh")); err != nil {
					t.Fatal(err)
				}
				if got := phase3ReadWire(t, peer); string(got.Body) != "fresh" || re.SendState != NotSent {
					t.Fatalf("wire=%q Unknown=%t", got.Body, re.SendState == Unknown)
				}
			})
		}
	}
}

func TestAuditD029LateReply(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	for _, role := range []string{"client", "server"} {
		for _, path := range []string{"reply", "token"} {
			for _, mode := range []string{"deadline", "cancel"} {
				t.Run(role+"/"+path+"/"+mode, func(t *testing.T) {
					r := phase5New(t, role, phase5Config{})
					peer, conn := r.open(t, "late")
					phase4OwnershipInput(t, peer, 1, nil)
					req := phase2Receive(t, r.incoming)
					primary := phase5Deadline(10)
					var ctx context.Context = primary
					var end = context.CancelFunc(func() { primary.finish(context.DeadlineExceeded) })
					want := context.DeadlineExceeded
					if mode == "cancel" {
						ctx, end = context.WithCancel(context.Background())
						want = context.Canceled
					}
					done := make(chan error, 1)
					go func() { done <- r.stop(ctx) }()
					phase5Draining(t, r, conn)
					end()
					if !errors.Is(ctx.Err(), want) {
						t.Fatal(ctx.Err())
					}
					var err error
					if path == "reply" {
						err = req.Reply(nil, StatusOK)
					} else if role == "client" {
						err = r.client.SendResponse(req.ResponseToken(), nil, StatusOK)
					} else {
						err = r.server.SendResponse(req.ResponseToken(), nil, StatusOK)
					}
					stopErr := phase2Receive(t, done)
					if !errors.Is(stopErr, want) || err == nil {
						t.Fatalf("late admission=%v Stop=%v", err, stopErr)
					}
				})
			}
		}
	}
}

func TestAuditD034UnusedCredit(t *testing.T) {
	r := phase4OptionsNew(t, "Client", ProtocolV2, SessionConfig{ResponseBytes: 4106}, OwnerLimits{ResponseBytes: 4106})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, release := make(chan error, 1), make(chan struct{})
	defer close(release)
	opt := WithMaxResponseBytes(4096)
	_, err := r.request(ctx, true, func(_ Response, err error) { entered <- err; <-release }, opt)
	if err != nil {
		t.Fatal(err)
	}
	r.frame(t)
	cancel()
	if !errors.Is(phase2Receive(t, entered), context.Canceled) {
		t.Fatal("missing cancellation")
	}
	s, o := r.conn.Stats(), r.stats()
	if s.Pending != 0 || o.Pending != 0 || s.AsyncSlots != 1 || o.AsyncSlots != 1 {
		t.Fatal(s, o)
	}
	_, err = r.request(context.Background(), true, func(Response, error) {}, opt)
	if s.ResponseBytes != 0 || o.ResponseBytes != 0 || err != nil {
		t.Fatalf("Session=%d Owner=%d second=%v", s.ResponseBytes, o.ResponseBytes, err)
	}
}

func TestAuditD075PeerClose(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role, func(t *testing.T) {
			r := phase5New(t, role, phase5Config{})
			peer, conn := r.open(t, "no-reply")
			phase4OwnershipInput(t, peer, 1, nil)
			phase2Receive(t, r.incoming)
			done := make(chan error, 1)
			go func() { done <- r.stop(context.Background()) }()
			phase5Draining(t, r, conn)
			peer.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			var b [1]byte
			n, err := peer.Read(b[:])
			var ne net.Error
			if n != 0 || !errors.As(err, &ne) || !ne.Timeout() {
				t.Fatalf("unexpected output %v %v", n, err)
			}
			phase5NoValue(t, done)
			peer.Close()
			if err := phase2Receive(t, done); err != nil {
				t.Fatal(err)
			}
		})
	}
}
```

### extra_test.go · a6663cbc86165519e8f5a6ae553d5e6aefc7c78b7d7bb4b3add3bb41372cf4f0

```go
package gofirst

import (
	"context"
	"errors"
	"fmt"
	"github.com/majiddarvishan/neta-go/internal/wire"
	"testing"
)

func TestAuditD009D018D051(t *testing.T) {
	for _, n := range []int{1, 2} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			c, conn, peer := phase4ConcurrencyClient(t, ClientConfig{Session: SessionConfig{CompletionConcurrency: n}, Workers: WorkerConfig{Completion: 3}})
			entry := phase4ConcurrencyEntry(conn)
			events := make(chan int, 6)
			gate3, release3 := phase4ConcurrencyGate(t)
			gate2, release2 := phase4ConcurrencyGate(t)
			var ids [4]uint32
			ctx1, ctx2 := phase5Deadline(5), phase5Deadline(10)
			for i := 1; i <= 3; i++ {
				var ctx context.Context = context.Background()
				if i == 1 {
					ctx = ctx1
				}
				if i == 2 {
					ctx = ctx2
				}
				phase4ConcurrencyAsync(t, conn, ctx, func(r Response, err error) {
					if i == 1 && !errors.Is(err, context.DeadlineExceeded) || i > 1 && (err != nil || string(r.Payload) != fmt.Sprint(i)) {
						events <- -i
						return
					}
					events <- i
					if i == 3 {
						<-gate3
					}
					if i == 2 {
						<-gate2
					}
				})
				ids[i] = phase3ReadWriteFrame(t, peer).Header.Sequence
			}
			expect := func(i int) {
				t.Helper()
				if got := phase2Receive(t, events); got != i {
					t.Fatalf("got %d want %d", got, i)
				}
			}
			phase4ConcurrencyResponse(t, peer, ids[3], "3")
			expect(3)
			phase4ConcurrencyResponse(t, peer, ids[2], "2")
			phase4ConcurrencyAwaitSlots(t, c, 3, 1)
			if n == 2 {
				expect(2)
			}
			ctx1.finish(context.DeadlineExceeded)
			phase4ConcurrencyAwaitSlots(t, c, 3, 0)
			ctx2.finish(context.DeadlineExceeded)
			entry.mu.Lock()
			m := entry.messages
			ok := m.completionRunning == n && len(m.completed) == 3-n && m.completed[0].sequence == ids[3-n] && m.completed[2-n].sequence == ids[1]
			entry.mu.Unlock()
			if !ok {
				t.Fatal("wrong queued results")
			}
			phase5NoValue(t, events)
			if n == 1 {
				release3()
				expect(2)
			}
			release2()
			expect(1)
			release3()
			phase4ConcurrencyAwaitSlots(t, c, 0, 0)
			phase5NoValue(t, events)
		})
	}
}

func TestAuditD033OwnerSlots(t *testing.T) {
	s, connect := phase4ConcurrencyServer(t, ServerConfig{Handlers: Handlers{OnRequest: func(IncomingRequest) {}}, Session: SessionConfig{AsyncSlots: 3}, OwnerLimits: OwnerLimits{AsyncSlots: 2}})
	a, p := connect("a")
	b, q := connect("b")
	start, release := phase4ConcurrencyGate(t)
	hold, unblock := phase4ConcurrencyGate(t)
	entered := make(chan struct{}, 2)
	nested := make(chan error, 1)
	phase4ConcurrencyAsync(t, a, context.Background(), func(Response, error) {
		entered <- struct{}{}
		<-start
		_, err := a.Request(context.Background(), nil)
		nested <- err
		<-hold
	})
	phase4ConcurrencyAsync(t, b, context.Background(), func(Response, error) { entered <- struct{}{}; <-hold })
	phase4ConcurrencyResponse(t, p, phase3ReadWriteFrame(t, p).Header.Sequence, "a")
	phase4ConcurrencyResponse(t, q, phase3ReadWriteFrame(t, q).Header.Sequence, "b")
	phase2Receive(t, entered)
	phase2Receive(t, entered)
	if s.Stats().AsyncSlots != 2 || s.Stats().Pending != 0 {
		t.Fatal(s.Stats())
	}
	if err := a.RequestAsync(context.Background(), nil, func(Response, error) { t.Error("rejected callback") }); !errors.Is(err, ErrCapacity) || a.Stats().AsyncSlots != 1 || b.Stats().AsyncSlots != 1 {
		t.Fatal(err)
	}
	release()
	phase4ConcurrencyResponse(t, p, phase3ReadWriteFrame(t, p).Header.Sequence, "ok")
	if err := phase2Receive(t, nested); err != nil {
		t.Fatal(err)
	}
	unblock()
}

func TestAuditD035Wrap(t *testing.T) {
	for _, busy := range []uint32{0, 2} {
		t.Run(fmt.Sprint(busy), func(t *testing.T) {
			c, conn, peer := phase4ConcurrencyClient(t, ClientConfig{})
			e := phase4ConcurrencyEntry(conn)
			send := func(want uint32) {
				phase4ConcurrencyAsync(t, conn, context.Background(), func(Response, error) {})
				if got := phase3ReadWriteFrame(t, peer).Header.Sequence; got != want {
					t.Fatal(got, want)
				}
			}
			for i := uint32(1); i <= busy; i++ {
				send(i)
			}
			e.mu.Lock()
			e.owner.mu.Lock()
			e.messages.next = ^uint32(0) - 1
			e.owner.mu.Unlock()
			e.mu.Unlock()
			send(^uint32(0))
			send(busy + 1)
			if cur, ok := c.Connection(); !ok || cur.Info().ID != conn.Info().ID || conn.Stats().Pending != int(busy)+2 {
				t.Fatal("generation or pending changed")
			}
		})
	}
}

func TestAuditD046ByteBoundary(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, level := range []string{"owner", "session"} {
			for _, credit := range []int64{4106, wire.MaxFrameSize} {
				for _, short := range []int64{0, 1} {
					t.Run(fmt.Sprintf("%v/%s/%d/%d", async, level, credit, short), func(t *testing.T) {
						s, o := SessionConfig{}, OwnerLimits{}
						if level == "owner" {
							o.ResponseBytes = credit - short
						} else {
							s.ResponseBytes = credit - short
						}
						r := phase4OptionsNew(t, "Client", ProtocolV2, s, o)
						var opts []RequestOption
						if credit == 4106 {
							opts = []RequestOption{WithMaxResponseBytes(4096)}
						}
						ctx, cancel := context.WithTimeout(context.Background(), 2e9)
						defer cancel()
						if short == 1 {
							_, err := r.request(ctx, async, func(Response, error) { t.Error("callback after rejection") }, opts...)
							phase4OptionsError(t, err, ErrCapacity, NotSent)
							r.empty(t)
							phase5NoValue(t, r.observed.writes)
							return
						}
						call := r.start(t, ctx, async, opts...)
						f := r.frame(t)
						r.credits(t, credit, 1)
						r.reply(t, f.Header.Sequence, nil)
						if v := phase4OptionsGet(t, call); v.err != nil {
							t.Fatal(v.err)
						}
						r.empty(t)
					})
				}
			}
		}
	}
}

func TestAuditD050Discard(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			t.Run(fmt.Sprintf("%v/%v", async, cause), func(t *testing.T) {
				r := phase4OptionsNew(t, "Client", ProtocolV2, SessionConfig{}, OwnerLimits{})
				ctx := phase5Deadline(1)
				call := r.start(t, ctx, async, WithMaxResponseBytes(4096))
				f := r.frame(t)
				raw, _ := wire.EncodeStreamResponse(f.Header.Sequence, wire.StatusOK, make([]byte, 4097))
				phase3InboundWrite(t, r.peer, raw[:100])
				phase3InboundWrite(t, r.peer, raw[100:101])
				ctx.finish(cause)
				phase4OptionsError(t, phase4OptionsGet(t, call).err, cause, Unknown)
				phase3InboundWrite(t, r.peer, raw[101:])
				r.empty(t)
				next := r.start(t, context.Background(), async)
				g := r.frame(t)
				r.reply(t, g.Header.Sequence, []byte("ok"))
				if v := phase4OptionsGet(t, next); v.err != nil || string(v.response.Payload) != "ok" || call.calls.Load() != 1 {
					t.Fatal(v)
				}
			})
		}
	}
}
```

### ownership_test.go · 7cd81e4846c14c9d67f2850851b45d61f97200c87f5fa0ac10684e25e17c022c

```go
package gofirst

import (
	"bytes"
	"context"
	"runtime"
	"testing"
)

func TestAuditD039ConcurrentRead(t *testing.T) {
	for _, mode := range []string{"incoming", "sync", "async"} {
		t.Run(mode, func(t *testing.T) {
			r := phase4OwnershipNew(t, Handlers{})
			peer, conn := r.peer(t, "concurrent")
			original := bytes.Repeat([]byte("original"), 1024)
			var data []byte
			if mode == "incoming" {
				phase4OwnershipInput(t, peer, 10, original)
				data = phase2Receive(t, r.incoming).Payload
			} else {
				result := make(chan requestResult, 1)
				done := func(res Response, err error) { result <- requestResult{res, err} }
				if mode == "sync" {
					go func() { done(conn.Request(context.Background(), nil)) }()
				} else if err := conn.RequestAsync(context.Background(), nil, done); err != nil {
					t.Fatal(err)
				}
				f := phase3InboundFrame(t, peer)
				phase4OwnershipResponse(t, peer, f.Header.Sequence, original)
				received := phase2Receive(t, result)
				if received.err != nil {
					t.Fatal(received.err)
				}
				data = received.response.Payload
			}
			phase4OwnershipIdle(t, r)
			ready, stop, done := make(chan struct{}), make(chan struct{}), make(chan bool, 1)
			defer func() {
				close(stop)
				if !phase2Receive(t, done) {
					t.Error("concurrent mutation")
				}
			}()
			go func() {
				close(ready)
				for {
					if !bytes.Equal(data, original) {
						done <- false
						return
					}
					select {
					case <-stop:
						done <- true
						return
					default:
						runtime.Gosched()
					}
				}
			}()
			<-ready
			for i := uint32(100); i < 116; i++ {
				phase4OwnershipInput(t, peer, i, bytes.Repeat([]byte{byte(i)}, len(original)))
				phase2Receive(t, r.incoming)
			}
			phase4OwnershipIdle(t, r)
			conn.Close()
			if !bytes.Equal(data, original) {
				t.Fatal("payload changed")
			}
		})
	}
}
```
