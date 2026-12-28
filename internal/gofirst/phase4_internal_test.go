package gofirst

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func phase4InternalServer(t *testing.T, hook func(string), handlers Handlers) *phase4OwnershipRig {
	t.Helper()
	r := &phase4OwnershipRig{
		listener: &phase3InboundListener{accepted: make(chan net.Conn, 8), closed: make(chan struct{})},
		bound:    make(chan Connection, 8), incoming: make(chan IncomingRequest, 8),
	}
	if handlers.OnRequest == nil {
		handlers.OnRequest = func(req IncomingRequest) { r.incoming <- req }
	}
	handlers.OnBound = func(c Connection) { r.bound <- c }
	idle := time.Duration(0)
	var err error
	r.server, err = NewServer(ServerConfig{Listener: r.listener, Session: SessionConfig{EnquireIdle: &idle}, Workers: WorkerConfig{Application: 1, Completion: 1, Lifecycle: 1}, Handlers: handlers})
	if err != nil {
		t.Fatal(err)
	}
	r.server.owner.owner.internalTestHook = hook
	t.Cleanup(func() {
		r.server.owner.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.server.WaitCallbacks(ctx); err != nil {
			t.Error(err)
		}
	})
	if err := r.server.Start(); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPhase4InternalReaderRequestCause(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, report := range []bool{false, true} {
			for _, state := range []SendState{NotSent, Unknown} {
				t.Run(fmt.Sprintf("async=%t/report=%t/state=%d", async, report, state), func(t *testing.T) {
					readerEntered, trigger := make(chan struct{}), make(chan struct{})
					writerEntered, releaseWriter := make(chan struct{}), make(chan struct{})
					fire := sync.OnceFunc(func() { close(trigger) })
					release := sync.OnceFunc(func() { close(releaseWriter) })
					t.Cleanup(release)
					t.Cleanup(fire)
					cause := errors.New("injected frame-local fault")
					hook := func(point string) {
						switch point {
						case "reader.header":
							close(readerEntered)
							<-trigger
							panic(cause)
						case "writer.frame":
							if state == NotSent {
								close(writerEntered)
								<-releaseWriter
							}
						}
					}
					reports := make(chan InternalError, 2)
					handlers := Handlers{}
					if report {
						handlers.OnInternalError = func(e InternalError) { reports <- e }
					}
					r := phase4InternalServer(t, hook, handlers)
					peer, conn := r.peer(t, "internal")
					phase2Receive(t, readerEntered)
					if state == NotSent {
						if err := conn.SendOneWay([]byte("hold writer")); err != nil {
							t.Fatal(err)
						}
						phase2Receive(t, writerEntered)
					}
					result := make(chan error, 2)
					if async {
						if err := conn.RequestAsync(context.Background(), []byte("pending"), func(_ Response, err error) { result <- err }, WithMaxResponseBytes(16)); err != nil {
							t.Fatal(err)
						}
					} else {
						go func() {
							_, err := conn.Request(context.Background(), []byte("pending"), WithMaxResponseBytes(16))
							result <- err
						}()
					}
					registry := r.server.owner.owner
					phase2AwaitRegistry(t, registry, func() bool { return registry.messages.used.Pending == 1 })
					if state == Unknown {
						frame := phase3ReadWriteFrame(t, peer)
						if frame.Header.Command != wire.CommandStreamRequest {
							t.Fatalf("not request: %+v", frame.Header)
						}
					}
					fire()
					err := phase2Receive(t, result)
					phase4OptionsError(t, err, ErrInternal, state)
					if !errors.Is(err, cause) {
						t.Fatalf("lost underlying cause: %v", err)
					}
					if report {
						e := phase2Receive(t, reports)
						if e.Scope != ScopeConnection || e.ConnectionID == nil || *e.ConnectionID != conn.Info().ID || len(e.Stack) == 0 || !errors.Is(e.Cause, ErrInternal) {
							t.Fatalf("incomplete report: %+v", e)
						}
					}
					release()
					phase4OwnershipIdle(t, r)
					if !errors.Is(conn.Stats().LastCloseCause, ErrInternal) {
						t.Fatalf("lost close cause: %v", conn.Stats().LastCloseCause)
					}
					select {
					case err := <-result:
						t.Fatalf("second result: %v", err)
					default:
					}
					select {
					case e := <-reports:
						t.Fatalf("second report: %+v", e)
					default:
					}
				})
			}
		}
	}
}

func TestPhase4InternalReplyDoesNotRequireApplicationRecover(t *testing.T) {
	cause := errors.New("injected response encoder fault")
	reports, results := make(chan InternalError, 2), make(chan error, 2)
	r := phase4InternalServer(t, func(point string) {
		if point == "reply.encode" {
			panic(cause)
		}
	}, Handlers{
		OnRequest:       func(req IncomingRequest) { results <- req.Reply([]byte("reply"), StatusOK) },
		OnInternalError: func(e InternalError) { reports <- e },
	})
	peer, conn := r.peer(t, "reply-fault")
	phase4OwnershipInput(t, peer, 42, []byte("request"))
	if err := phase2Receive(t, results); !errors.Is(err, ErrInternal) || !errors.Is(err, cause) {
		t.Fatalf("Reply did not contain internal panic: %v", err)
	}
	if event := phase2Receive(t, reports); event.Scope != ScopeConnection || event.ConnectionID == nil || *event.ConnectionID != conn.Info().ID {
		t.Fatalf("report: %+v", event)
	}
	phase4OwnershipIdle(t, r)
	phase3AssertNoCredits(t, conn.Stats())
}

func TestPhase4InternalOwnerRequestCause(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, report := range []bool{false, true} {
			for _, state := range []SendState{NotSent, Unknown} {
				t.Run(fmt.Sprintf("async=%t/report=%t/state=%d", async, report, state), func(t *testing.T) {
					acceptEntered, trigger := make(chan struct{}), make(chan struct{})
					writerEntered, unblock := make(chan struct{}), make(chan struct{})
					fire := sync.OnceFunc(func() { close(trigger) })
					release := sync.OnceFunc(func() { close(unblock) })
					t.Cleanup(release)
					t.Cleanup(fire)
					accepts := 0
					hook := func(point string) {
						if point == "owner.accept" {
							accepts++
							if accepts == 2 {
								close(acceptEntered)
								<-trigger
								panic("owner accept machinery")
							}
						}
						if point == "writer.frame" && state == NotSent {
							close(writerEntered)
							<-unblock
						}
					}
					reports := make(chan InternalError, 2)
					handlers := Handlers{}
					if report {
						handlers.OnInternalError = func(e InternalError) { reports <- e }
					}
					r := phase4InternalServer(t, hook, handlers)
					peer, conn := r.peer(t, "owner-internal")
					phase2Receive(t, acceptEntered)
					if state == NotSent {
						if err := conn.SendOneWay([]byte("writer gate")); err != nil {
							t.Fatal(err)
						}
						phase2Receive(t, writerEntered)
					}
					result := make(chan error, 2)
					if async {
						if err := conn.RequestAsync(context.Background(), []byte("pending"), func(_ Response, err error) { result <- err }, WithMaxResponseBytes(16)); err != nil {
							t.Fatal(err)
						}
					} else {
						go func() {
							_, err := conn.Request(context.Background(), []byte("pending"), WithMaxResponseBytes(16))
							result <- err
						}()
					}
					registry := r.server.owner.owner
					phase2AwaitRegistry(t, registry, func() bool { return registry.messages.used.Pending == 1 })
					if state == Unknown {
						_ = phase3ReadWriteFrame(t, peer)
					}
					fire()
					phase4OptionsError(t, phase2Receive(t, result), ErrInternal, state)
					if report {
						e := phase2Receive(t, reports)
						if e.Scope != ScopeOwner || e.ConnectionID != nil || len(e.Stack) == 0 {
							t.Fatalf("owner report: %+v", e)
						}
					}
					release()
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					if err := r.server.WaitCallbacks(ctx); err != nil {
						t.Fatal(err)
					}
					phase3AssertNoCredits(t, r.server.Stats())
					if !errors.Is(conn.Stats().LastCloseCause, ErrInternal) {
						t.Fatalf("lost owner cause: %v", conn.Stats().LastCloseCause)
					}
					if err := r.server.Start(); !errors.Is(err, errConnecting) && !errors.Is(err, ErrStopped) {
						t.Fatalf("restarted stopped owner: %v", err)
					}
					select {
					case err := <-result:
						t.Fatalf("second result: %v", err)
					default:
					}
					select {
					case e := <-reports:
						t.Fatalf("second report: %+v", e)
					default:
					}
				})
			}
		}
	}
}

func TestPhase4InternalQueuedCompletionRemainsFinal(t *testing.T) {
	trigger, acceptEntered := make(chan struct{}), make(chan struct{})
	fire := sync.OnceFunc(func() { close(trigger) })
	firstEntered, unblock := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(unblock) })
	t.Cleanup(release)
	t.Cleanup(fire)
	accepts := 0
	reports := make(chan InternalError, 2)
	r := phase4InternalServer(t, func(point string) {
		if point == "owner.accept" {
			accepts++
			if accepts == 2 {
				close(acceptEntered)
				<-trigger
				panic("owner fault after settlement")
			}
		}
	}, Handlers{OnInternalError: func(e InternalError) { reports <- e }})
	peer, conn := r.peer(t, "settled")
	phase2Receive(t, acceptEntered)
	if err := conn.RequestAsync(context.Background(), []byte("first"), func(Response, error) { close(firstEntered); <-unblock }, WithMaxResponseBytes(32)); err != nil {
		t.Fatal(err)
	}
	frame := phase3ReadWriteFrame(t, peer)
	phase4OwnershipResponse(t, peer, frame.Header.Sequence, []byte("first"))
	phase2Receive(t, firstEntered)
	second := make(chan phase4OptionsResult, 2)
	if err := conn.RequestAsync(context.Background(), []byte("second"), func(response Response, err error) { second <- phase4OptionsResult{response, err} }, WithMaxResponseBytes(32)); err != nil {
		t.Fatal(err)
	}
	frame = phase3ReadWriteFrame(t, peer)
	phase4OwnershipResponse(t, peer, frame.Header.Sequence, []byte("immutable"))
	registry := r.server.owner.owner
	phase2AwaitRegistry(t, registry, func() bool { return registry.messages.used.Pending == 0 })
	fire()
	_ = phase2Receive(t, reports)
	release()
	result := phase2Receive(t, second)
	if result.err != nil || string(result.response.Payload) != "immutable" {
		t.Fatalf("settled result changed: %+v", result)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.server.WaitCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	phase3AssertNoCredits(t, r.server.Stats())
	select {
	case value := <-second:
		t.Fatalf("duplicate result: %+v", value)
	default:
	}
}

// 415: settle through real Reader, context AfterFunc and request timer paths
// while an independent owner fault competes. Force both winners as well as a
// simultaneous release; a previously final result must never be replaced.
func TestPhase4InternalFinalizationRaces(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, competitor := range []string{"response", "cancel", "timeout"} {
			for _, order := range []string{"before", "after", "race"} {
				t.Run(fmt.Sprintf("async=%t/%s/%s", async, competitor, order), func(t *testing.T) {
					trigger, acceptEntered := make(chan struct{}), make(chan struct{})
					fire := sync.OnceFunc(func() { close(trigger) })
					t.Cleanup(fire)
					accepts := 0
					reports := make(chan InternalError, 2)
					r := phase4InternalServer(t, func(point string) {
						if point == "owner.accept" {
							accepts++
							if accepts == 2 {
								close(acceptEntered)
								<-trigger
								panic("independent owner fault")
							}
						}
					}, Handlers{OnInternalError: func(e InternalError) { reports <- e }})
					peer, conn := r.peer(t, "finalization")
					phase2Receive(t, acceptEntered)
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					result := make(chan phase4OptionsResult, 2)
					done := func(response Response, err error) { result <- phase4OptionsResult{response, err} }
					if async {
						if err := conn.RequestAsync(ctx, nil, done, WithMaxResponseBytes(16)); err != nil {
							t.Fatal(err)
						}
					} else {
						go func() { response, err := conn.Request(ctx, nil, WithMaxResponseBytes(16)); done(response, err) }()
					}
					frame := phase3ReadWriteFrame(t, peer)
					entry := phase4ConcurrencyEntry(conn)
					registry := r.server.owner.owner
					compete := func() {
						switch competitor {
						case "response":
							bytes, _ := wire.EncodeStreamResponse(frame.Header.Sequence, wire.StatusOK, []byte("winner"))
							_, _ = peer.Write(bytes)
						case "cancel":
							cancel()
						case "timeout":
							// Move only the clock input; settlement is still performed by
							// the production timer goroutine, never by the test.
							entry.mu.Lock()
							registry.mu.Lock()
							if p := entry.messages.pending[frame.Header.Sequence]; p != nil {
								entry.messages.deadlines.remove(p)
								p.deadline = time.Now().Add(-time.Second)
								entry.messages.deadlines.add(p)
							}
							entry.signalMessagesLocked()
							registry.mu.Unlock()
							entry.mu.Unlock()
						}
					}
					switch order {
					case "before":
						compete()
						phase2AwaitRegistry(t, registry, func() bool { return registry.messages.used.Pending == 0 })
						fire()
					case "after":
						fire()
						_ = phase2Receive(t, reports)
						compete()
					case "race":
						start, finished := make(chan struct{}), make(chan struct{}, 2)
						go func() { <-start; compete(); finished <- struct{}{} }()
						go func() { <-start; fire(); finished <- struct{}{} }()
						close(start)
						phase2Receive(t, finished)
						phase2Receive(t, finished)
					}
					got := phase2Receive(t, result)
					if order != "after" {
						_ = phase2Receive(t, reports)
					}
					cause := error(context.Canceled)
					if competitor == "timeout" {
						cause = ErrRequestTimeout
					}
					if got.err == nil {
						if competitor != "response" || order == "after" || string(got.response.Payload) != "winner" {
							t.Fatalf("unexpected response: %+v", got)
						}
					} else {
						if order == "after" || errors.Is(got.err, ErrInternal) {
							if order == "before" {
								t.Fatalf("replaced settled result: %v", got.err)
							}
							phase4OptionsError(t, got.err, ErrInternal, Unknown)
						} else {
							if competitor == "response" {
								t.Fatalf("unexpected response error: %v", got.err)
							}
							phase4OptionsError(t, got.err, cause, Unknown)
						}
					}
					wait, stop := context.WithTimeout(context.Background(), 5*time.Second)
					defer stop()
					if err := r.server.WaitCallbacks(wait); err != nil {
						t.Fatal(err)
					}
					phase3AssertNoCredits(t, r.server.Stats())
					select {
					case duplicate := <-result:
						t.Fatalf("duplicate result: %+v", duplicate)
					default:
					}
					select {
					case duplicate := <-reports:
						t.Fatalf("duplicate report: %+v", duplicate)
					default:
					}
				})
			}
		}
	}
}

func TestPhase4InternalErrorWithoutRequestMetadata(t *testing.T) {
	for _, err := range []error{ErrInternal, errors.New("plain error"), fmt.Errorf("outer: %w", ErrInternal)} {
		var request *RequestError
		if errors.As(err, &request) {
			t.Fatalf("plain error acquired send-state metadata: %v", err)
		}
	}
}

func TestPhase4InternalOrdinaryDisconnectDoesNotReport(t *testing.T) {
	reports := make(chan InternalError, 1)
	r := phase4InternalServer(t, nil, Handlers{OnInternalError: func(e InternalError) { reports <- e }})
	peer, conn := r.peer(t, "ordinary")
	_ = peer.Close()
	phase2AwaitRegistry(t, r.server.owner.owner, func() bool { return r.server.owner.owner.active == 0 })
	r.server.owner.shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.server.WaitCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	if errors.Is(conn.Stats().LastCloseCause, ErrInternal) {
		t.Fatal("ordinary close became internal")
	}
	select {
	case e := <-reports:
		t.Fatalf("ordinary disconnect reported: %+v", e)
	default:
	}
}
