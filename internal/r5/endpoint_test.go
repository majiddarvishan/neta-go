package r5

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	neta "github.com/majiddarvishan/neta-go"
)

type endpointObservation struct {
	meta    Meta
	payload []byte
}

func endpointTestHooks(requests chan endpointObservation, closes chan Meta, replyErrors chan error) Hooks {
	return Hooks{
		Request: func(meta Meta, payload []byte, reply func([]byte) error) {
			requests <- endpointObservation{meta, append([]byte(nil), payload...)}
			if err := reply(payload); err != nil {
				replyErrors <- err
			}
		},
		Close: func(meta Meta, err error) {
			var report *EndpointInternalError
			if errors.As(err, &report) {
				replyErrors <- err
				return
			}
			closes <- meta
		},
	}
}

func endpointTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func endpointTestCleanup(t *testing.T, endpoints ...Endpoint) {
	t.Helper()
	t.Cleanup(func() {
		for _, endpoint := range endpoints {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = endpoint.Stop(ctx)
			cancel()
			ctx, cancel = context.WithTimeout(context.Background(), time.Second)
			if err := endpoint.WaitCallbacks(ctx); err != nil {
				t.Errorf("cleanup WaitCallbacks: %v", err)
			}
			cancel()
		}
	})
}

// These are low-count correctness checks over loopback, not a load test or
// performance/latency qualification of either implementation.
func TestEndpointLoopback(t *testing.T) {
	for _, test := range []struct{ implementation, mode string }{{"candidate", "P"}, {"candidate", "M"}, {"candidate", "T"}, {"reference", "P"}, {"reference", "M"}} {
		t.Run(test.implementation+"/"+test.mode, func(t *testing.T) {
			ctx := endpointTestContext(t)
			serverRequests := make(chan endpointObservation, 16)
			clientRequests := make(chan endpointObservation, 16)
			serverCloses := make(chan Meta, 8)
			clientCloses := make(chan Meta, 8)
			replyErrors := make(chan error, 16)
			server, err := NewServerEndpoint(EndpointConfig{Implementation: test.implementation, Mode: test.mode, Address: "127.0.0.1:0", Sessions: 2, Hooks: endpointTestHooks(serverRequests, serverCloses, replyErrors)})
			if err != nil {
				t.Fatal(err)
			}
			endpointTestCleanup(t, server)
			client, err := NewClientEndpoint(EndpointConfig{Implementation: test.implementation, Mode: test.mode, Address: server.Address(), Sessions: 2, Hooks: endpointTestHooks(clientRequests, clientCloses, replyErrors)})
			if err != nil {
				t.Fatal(err)
			}
			endpointTestCleanup(t, client)
			if client.Address() != server.Address() {
				t.Fatal("client Address did not retain remote address")
			}
			for _, endpoint := range []Endpoint{client, server, client, server} {
				if err := endpoint.Ready(ctx); err != nil {
					t.Fatalf("Ready: %v", err)
				}
			}
			knownClient := make(map[uint64]bool)
			knownServer := make(map[uint64]bool)
			for direction, route := range []struct {
				sender    Endpoint
				received  <-chan endpointObservation
				sourceIDs map[uint64]bool
				targetIDs map[uint64]bool
			}{{client, serverRequests, knownClient, knownServer}, {server, clientRequests, knownServer, knownClient}} {
				for session := uint32(0); session < 2; session++ {
					var last Meta
					for _, syncCall := range []bool{false, true} {
						payload := bytes.Repeat([]byte{byte(40 + direction*10 + int(session))}, PayloadSize)
						var response Reply
						if syncCall {
							response, err = route.sender.Sync(ctx, session, payload)
						} else {
							completed := make(chan Reply, 2)
							meta, sendErr := route.sender.Async(ctx, session, payload, func(reply Reply) { completed <- reply })
							if sendErr != nil {
								t.Fatal(sendErr)
							}
							if meta.Connection == 0 || test.implementation == "candidate" && meta.Sequence != 0 || test.implementation == "reference" && meta.Sequence == 0 {
								t.Fatalf("unexpected Async return metadata: %+v", meta)
							}
							select {
							case response = <-completed:
							case <-ctx.Done():
								t.Fatal(ctx.Err())
							}
							if response.Connection != meta.Connection || meta.Sequence != 0 && response.Sequence != meta.Sequence {
								t.Fatalf("completion/return mismatch: %+v / %+v", response.Meta, meta)
							}
							select {
							case <-completed:
								t.Fatal("duplicate completion")
							default:
							}
						}
						if err != nil || response.Result != ResultOK || !bytes.Equal(response.Payload, payload) || response.Connection == 0 || response.Sequence == 0 {
							t.Fatalf("echo: result=%+v error=%v", response, err)
						}
						if last.Connection != 0 && (last.Connection != response.Connection || last.Sequence == response.Sequence) {
							t.Fatalf("connection changed or sequence reused: %+v / %+v", last, response.Meta)
						}
						last = response.Meta
						route.sourceIDs[response.Connection] = true
						select {
						case observed := <-route.received:
							if observed.meta.Connection == 0 || observed.meta.Sequence != response.Sequence || !bytes.Equal(observed.payload, payload) {
								t.Fatalf("handler metadata/payload mismatch: %+v / %+v", observed.meta, response.Meta)
							}
							route.targetIDs[observed.meta.Connection] = true
						case <-ctx.Done():
							t.Fatal(ctx.Err())
						}
					}
				}
			}
			if len(knownClient) != 2 || len(knownServer) != 2 {
				t.Fatalf("identities not unique per connection: client=%v server=%v", knownClient, knownServer)
			}
			var unexpected atomic.Int32
			for _, endpoint := range []Endpoint{client, server} {
				completion := func(Reply) { unexpected.Add(1) }
				canceled, cancel := context.WithCancel(context.Background())
				cancel()
				if _, err := endpoint.Async(canceled, 0, []byte("canceled"), completion); !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled Async: %v", err)
				}
				if reply, err := endpoint.Sync(canceled, 0, []byte("canceled")); !errors.Is(err, context.Canceled) || reply.Result != ResultReject {
					t.Fatalf("canceled Sync: %+v / %v", reply, err)
				}
				if _, err := endpoint.Async(ctx, 2, []byte("bad session"), completion); err == nil {
					t.Fatal("Async accepted invalid session")
				}
				if _, err := endpoint.Async(ctx, 0, []byte("nil completion"), nil); err == nil {
					t.Fatal("Async accepted nil completion")
				}
				if _, err := endpoint.Async(ctx, 0, make([]byte, 1<<20), completion); err == nil {
					t.Fatal("Async accepted overlarge frame")
				}
				snapshot := endpoint.Snapshot().(map[string]any)
				if snapshot["configuration"] == nil || snapshot["busy_agreed"] != true || snapshot["automatic_retry"] != false {
					t.Fatalf("incomplete snapshot: %v", snapshot)
				}
				if _, err := json.Marshal(snapshot); err != nil {
					t.Fatalf("snapshot not JSON serializable: %v", err)
				}
			}
			if err := client.Stop(ctx); err != nil {
				t.Fatalf("client Stop: %v", err)
			}
			if err := server.Stop(ctx); err != nil {
				t.Fatalf("server Stop: %v", err)
			}
			for _, endpoint := range []Endpoint{client, server} {
				if err := endpoint.WaitCallbacks(ctx); err != nil {
					t.Fatal(err)
				}
				var completions atomic.Int32
				if _, err := endpoint.Async(ctx, 0, []byte("after stop"), func(Reply) { completions.Add(1) }); err == nil {
					t.Fatal("Async accepted after Stop")
				}
				if err := endpoint.WaitCallbacks(ctx); err != nil || completions.Load() != 0 {
					t.Fatalf("direct error invoked completion: %v / %d", err, completions.Load())
				}
			}
			if unexpected.Load() != 0 {
				t.Fatalf("direct errors produced completions: %d", unexpected.Load())
			}
			for _, observed := range []struct {
				closes <-chan Meta
				known  map[uint64]bool
			}{{clientCloses, knownClient}, {serverCloses, knownServer}} {
				for i := 0; i < 2; i++ {
					select {
					case meta := <-observed.closes:
						if !observed.known[meta.Connection] {
							t.Fatalf("Close did not use actual local connection identity: %+v", meta)
						}
						delete(observed.known, meta.Connection)
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					}
				}
			}
			select {
			case err := <-replyErrors:
				t.Fatalf("reply/internal error: %v", err)
			default:
			}
			if len(serverRequests) != 0 || len(clientRequests) != 0 {
				t.Fatal("extra handler delivery (unexpected retry)")
			}
		})
	}
}

func TestEndpointRequestEntryBeforeMetadata(t *testing.T) {
	for _, implementation := range []string{"candidate", "reference"} {
		t.Run(implementation, func(t *testing.T) {
			ctx := endpointTestContext(t)
			serverStamped, clientStamped := make(chan struct{}, 16), make(chan struct{}, 16)
			entries := make(chan Stamp, 2)
			completed := make(chan Reply, 2)
			var fallback atomic.Int32
			want := Stamp{MonoNS: 123, WallNS: 456}
			hooks := Hooks{
				Now: func() Stamp { serverStamped <- struct{}{}; return want },
				RequestAt: func(entry Stamp, _ Meta, payload []byte, reply func([]byte) error) {
					entries <- entry
					_ = reply(payload)
				},
				Request: func(_ Meta, payload []byte, reply func([]byte) error) { fallback.Add(1); _ = reply(payload) },
			}
			server, err := NewServerEndpoint(EndpointConfig{Implementation: implementation, Mode: "M", Address: "127.0.0.1:0", Sessions: 1, Hooks: hooks})
			if err != nil {
				t.Fatal(err)
			}
			endpointTestCleanup(t, server)
			clientHooks := hooks
			clientHooks.Now = func() Stamp { clientStamped <- struct{}{}; return want }
			client, err := NewClientEndpoint(EndpointConfig{Implementation: implementation, Mode: "M", Address: server.Address(), Sessions: 1, Hooks: clientHooks})
			if err != nil {
				t.Fatal(err)
			}
			endpointTestCleanup(t, client)
			if err := client.Ready(ctx); err != nil {
				t.Fatal(err)
			}
			if err := server.Ready(ctx); err != nil {
				t.Fatal(err)
			}
			for _, route := range []struct {
				sender, receiver Endpoint
				stamped          chan struct{}
			}{{client, server, serverStamped}, {server, client, clientStamped}} {
				for len(serverStamped) > 0 {
					<-serverStamped
				}
				for len(clientStamped) > 0 {
					<-clientStamped
				}
				unlock := func() {}
				if receiver, ok := route.receiver.(*referenceEndpoint); ok {
					receiver.identityMu.Lock()
					unlock = receiver.identityMu.Unlock
				}
				if _, err := route.sender.Async(ctx, 0, []byte("entry"), func(reply Reply) { completed <- reply }); err != nil {
					unlock()
					t.Fatal(err)
				}
				// With the reference metadata lock held, Now must already fire.
				select {
				case <-route.stamped:
				case <-ctx.Done():
					unlock()
					t.Fatal("metadata lookup preceded handler-entry stamp")
				}
				unlock()
				select {
				case entry := <-entries:
					if entry != want {
						t.Fatalf("RequestAt stamp: %+v", entry)
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				select {
				case reply := <-completed:
					if reply.Result != ResultOK {
						t.Fatalf("echo: %+v", reply)
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			if fallback.Load() != 0 {
				t.Fatal("Request fallback used despite RequestAt")
			}
		})
	}
}

func TestEndpointCandidateNotSentTimeout(t *testing.T) {
	// Sync and Async share this classifier. NotSent includes already-admitted
	// requests that expire while queued, so it must not imply ResultReject.
	for _, cause := range []error{neta.ErrRequestTimeout, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			response := neta.Response{ConnectionID: 11, Sequence: 17}
			err := &neta.RequestError{SendState: neta.NotSent, Cause: cause}
			reply := candidateReply(response, err)
			if reply.Result != ResultTimeout || reply.Connection != 11 || reply.Sequence != 17 {
				t.Fatalf("accepted queued NotSent timeout lost taxonomy/metadata: %+v", reply)
			}
		})
	}
}

func TestEndpointCandidateResponseLimit(t *testing.T) {
	for _, mode := range []string{"M", "T"} {
		t.Run(mode, func(t *testing.T) {
			ctx := endpointTestContext(t)
			hooks := Hooks{Request: func(_ Meta, payload []byte, reply func([]byte) error) { _ = reply(payload) }}
			server, err := NewServerEndpoint(EndpointConfig{Implementation: "candidate", Mode: mode, Address: "127.0.0.1:0", Sessions: 1, Hooks: hooks})
			if err != nil {
				t.Fatal(err)
			}
			endpointTestCleanup(t, server)
			client, err := NewClientEndpoint(EndpointConfig{Implementation: "candidate", Mode: mode, Address: server.Address(), Sessions: 1, Hooks: hooks})
			if err != nil {
				t.Fatal(err)
			}
			endpointTestCleanup(t, client)
			if err := client.Ready(ctx); err != nil {
				t.Fatal(err)
			}
			if err := server.Ready(ctx); err != nil {
				t.Fatal(err)
			}
			completed := make(chan Reply, 1)
			if _, err := client.Async(ctx, 0, make([]byte, PayloadSize+1), func(reply Reply) { completed <- reply }); err != nil {
				t.Fatal(err)
			}
			select {
			case reply := <-completed:
				if mode == "M" && (reply.Result != ResultOK || len(reply.Payload) != PayloadSize+1) || mode == "T" && reply.Result != ResultError {
					t.Fatalf("response limit was not applied for %s: %+v", mode, reply)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			snapshot := client.Snapshot().(map[string]any)
			if mode == "T" && (snapshot["max_response_bytes_option"] != PayloadSize || snapshot["source_resolved_response_reservation_bytes"] != PayloadSize+10) {
				t.Fatalf("T configuration snapshot: %v", snapshot)
			}
		})
	}
}

func TestEndpointInvalidConfig(t *testing.T) {
	valid := EndpointConfig{Implementation: "candidate", Mode: "M", Address: "127.0.0.1:1", Sessions: 1, Hooks: Hooks{Request: func(Meta, []byte, func([]byte) error) {}}}
	for _, mutate := range []func(*EndpointConfig){
		func(c *EndpointConfig) { c.Implementation = "other" }, func(c *EndpointConfig) { c.Mode = "other" },
		func(c *EndpointConfig) { c.Implementation, c.Mode = "reference", "T" },
		func(c *EndpointConfig) { c.Sessions = 0 }, func(c *EndpointConfig) { c.Sessions = 101 },
		func(c *EndpointConfig) { c.Address = "" }, func(c *EndpointConfig) { c.Address = "127.0.0.1:65536" },
		func(c *EndpointConfig) { c.Hooks.Request = nil },
	} {
		cfg := valid
		mutate(&cfg)
		for _, construct := range []func(EndpointConfig) (Endpoint, error){NewClientEndpoint, NewServerEndpoint} {
			if endpoint, err := construct(cfg); err == nil || endpoint != nil {
				t.Fatalf("invalid config accepted: %+v, %v", cfg, err)
			}
		}
	}
}

func TestEndpointReadyCancellationCleansUp(t *testing.T) {
	for _, implementation := range []string{"candidate", "reference"} {
		t.Run(implementation, func(t *testing.T) {
			hooks := Hooks{Request: func(Meta, []byte, func([]byte) error) {}}
			server, err := NewServerEndpoint(EndpointConfig{Implementation: implementation, Mode: "P", Address: "127.0.0.1:0", Sessions: 2, Hooks: hooks})
			if err != nil {
				t.Fatal(err)
			}
			endpointTestCleanup(t, server)
			address := server.Address()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			if err := server.Ready(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Ready cancellation: %v", err)
			}
			listener, err := net.Listen("tcp", address)
			if err != nil {
				t.Fatalf("Ready failure retained listener: %v", err)
			}
			_ = listener.Close()
			if err := server.WaitCallbacks(endpointTestContext(t)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEndpointClientReadyCancellationDuringBind(t *testing.T) {
	for _, implementation := range []string{"candidate", "reference"} {
		t.Run(implementation, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			accepted := make(chan net.Conn, 1)
			acceptDone := make(chan struct{})
			go func() {
				defer close(acceptDone)
				conn, err := listener.Accept()
				if err == nil {
					accepted <- conn
				}
			}()
			client, err := NewClientEndpoint(EndpointConfig{Implementation: implementation, Mode: "M", Address: listener.Addr().String(), Sessions: 1, Hooks: Hooks{Request: func(Meta, []byte, func([]byte) error) {}}})
			if err != nil {
				t.Fatal(err)
			}
			endpointTestCleanup(t, client)
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			if err := client.Ready(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Ready stalled Bind: %v", err)
			}
			select {
			case conn := <-accepted:
				defer conn.Close()
				_ = conn.SetReadDeadline(time.Now().Add(time.Second))
				// Consume the queued Bind, then require EOF from failed-Ready cleanup.
				buffer := make([]byte, 128)
				for {
					_, err := conn.Read(buffer)
					if err != nil {
						if !errors.Is(err, io.EOF) {
							t.Fatalf("failed-Ready connection did not reach EOF: %v", err)
						}
						break
					}
				}
			case <-time.After(time.Second):
				t.Fatal("no accepted connection")
			}
			_ = listener.Close()
			<-acceptDone
			if err := client.WaitCallbacks(endpointTestContext(t)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEndpointStopDoesNotWaitForCallbacks(t *testing.T) {
	for _, implementation := range []string{"candidate", "reference"} {
		t.Run(implementation, func(t *testing.T) {
			ctx := endpointTestContext(t)
			entered, release := make(chan struct{}), make(chan struct{})
			defer close(release)
			server, err := NewServerEndpoint(EndpointConfig{Implementation: implementation, Mode: "M", Address: "127.0.0.1:0", Sessions: 1, Hooks: Hooks{Request: func(Meta, []byte, func([]byte) error) { close(entered); <-release }}})
			if err != nil {
				t.Fatal(err)
			}
			endpointTestCleanup(t, server)
			client, err := NewClientEndpoint(EndpointConfig{Implementation: implementation, Mode: "M", Address: server.Address(), Sessions: 1, Hooks: Hooks{Request: func(Meta, []byte, func([]byte) error) {}}})
			if err != nil {
				t.Fatal(err)
			}
			endpointTestCleanup(t, client)
			if err := client.Ready(ctx); err != nil {
				t.Fatal(err)
			}
			if err := server.Ready(ctx); err != nil {
				t.Fatal(err)
			}
			done := make(chan Reply, 1)
			if _, err := client.Async(ctx, 0, []byte("held"), func(reply Reply) { done <- reply }); err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			stopErr := server.Stop(stopCtx)
			stopCancel()
			if stopErr != nil && !errors.Is(stopErr, context.DeadlineExceeded) {
				t.Fatal(stopErr)
			}
			waitCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			if err := server.WaitCallbacks(waitCtx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("blocked callback wait: %v", err)
			}
			cancel()
			select {
			case reply := <-done:
				if reply.Result != ResultError {
					t.Fatalf("closed request result: %+v", reply)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if err := client.Stop(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
