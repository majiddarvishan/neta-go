package gofirst

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type generationSocket struct {
	net.Conn
	writes atomic.Int64
	gate   *generationWriteGate
}

type generationWriteGate struct {
	enabled          atomic.Bool
	entered, release chan struct{}
}

func (s *generationSocket) Write(bytes []byte) (int, error) {
	s.writes.Add(1)
	if len(bytes) >= 5 && bytes[4] == 2 && s.gate != nil && s.gate.enabled.CompareAndSwap(true, false) {
		close(s.gate.entered)
		<-s.gate.release
	}
	return s.Conn.Write(bytes)
}

func phase2MessagePair(t *testing.T, role string, gate *generationWriteGate) (*Client, *Server, *[]*generationSocket, *sync.Mutex, <-chan string) {
	t.Helper()
	var mu sync.Mutex
	sockets := make([]*generationSocket, 0, 2)
	wrap := func(conn net.Conn) net.Conn {
		socket := &generationSocket{Conn: conn, gate: gate}
		mu.Lock()
		sockets = append(sockets, socket)
		mu.Unlock()
		return socket
	}
	requests := make(chan string, 8)
	handler := func(req IncomingRequest) {
		requests <- string(req.Payload)
		if err := req.Reply(req.Payload, StatusOK); err != nil && !errors.Is(err, ErrClosed) {
			t.Errorf("Reply: %v", err)
		}
	}
	listener := phase2OwnerListener(t)
	if role == "server" {
		listener.wrap = wrap
	}
	idle := time.Duration(0)
	server, err := NewServer(ServerConfig{Listener: listener, Session: SessionConfig{EnquireIdle: &idle}, Handlers: Handlers{OnRequest: handler}})
	if err != nil {
		t.Fatal(err)
	}
	clientCfg := ClientConfig{Address: listener.Addr().String(), SystemID: "peer", Session: SessionConfig{EnquireIdle: &idle}, Handlers: Handlers{OnRequest: handler}}
	if role == "client" {
		clientCfg.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
			if conn != nil {
				conn = wrap(conn)
			}
			return conn, err
		}
	}
	client, err := NewClient(clientCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		client.owner.shutdown()
		server.owner.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.WaitCallbacks(ctx); err != nil {
			t.Errorf("Client wait: %v", err)
		}
		if err := server.WaitCallbacks(ctx); err != nil {
			t.Errorf("Server wait: %v", err)
		}
	})
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	phase2AwaitRegistry(t, server.owner.owner, func() bool { return server.owner.owner.active == 1 })
	return client, server, &sockets, &mu, requests
}

func phase2ReplaceGeneration(t *testing.T, client *Client, server *Server) {
	t.Helper()
	old, ok := client.Connection()
	if !ok {
		t.Fatal("missing old connection")
	}
	old.Close()
	phase2AwaitRegistry(t, client.owner.connector.owner, func() bool { return client.owner.connector.owner.active == 0 })
	phase2AwaitRegistry(t, server.owner.owner, func() bool { return server.owner.owner.active == 0 })
	if err := client.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	phase2AwaitRegistry(t, server.owner.owner, func() bool { return server.owner.owner.active == 1 })
	fresh, ok := client.Connection()
	if !ok || fresh.Info().ID == old.Info().ID {
		t.Fatal("replacement reused generation")
	}
}

func TestPhase2GenerationChangedBeforeAdmissionBothRoles(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, operation := range []string{"sync", "async", "oneway"} {
			t.Run(role+"/"+operation, func(t *testing.T) {
				client, server, sockets, mu, requests := phase2MessagePair(t, role, nil)
				r := client.owner.connector.owner
				old, _ := client.Connection()
				if role == "server" {
					r = server.owner.owner
					old, _ = server.Connection("peer")
				}
				selected, release := make(chan struct{}), make(chan struct{})
				unblock := sync.OnceFunc(func() { close(release) })
				defer unblock()
				r.beforeAdmission = func() { close(selected); <-release }
				result := make(chan error, 1)
				var callbacks atomic.Int32
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					var err error
					if role == "client" {
						switch operation {
						case "sync":
							_, err = client.Request(ctx, []byte("old"))
						case "async":
							err = client.RequestAsync(ctx, []byte("old"), func(Response, error) { callbacks.Add(1) })
						case "oneway":
							err = client.SendOneWay([]byte("old"))
						}
					} else {
						switch operation {
						case "sync":
							_, err = server.Request(ctx, "peer", []byte("old"))
						case "async":
							err = server.RequestAsync(ctx, "peer", []byte("old"), func(Response, error) { callbacks.Add(1) })
						case "oneway":
							err = server.SendOneWay("peer", []byte("old"))
						}
					}
					result <- err
				}()
				phase2Receive(t, selected)
				phase2ReplaceGeneration(t, client, server)
				mu.Lock()
				if len(*sockets) != 2 {
					t.Fatalf("socket count=%d", len(*sockets))
				}
				before := [2]int64{(*sockets)[0].writes.Load(), (*sockets)[1].writes.Load()}
				mu.Unlock()
				unblock()
				err := phase2Receive(t, result)
				if !errors.Is(err, ErrConnectionChanged) {
					t.Fatalf("generation error=%v", err)
				}
				if operation != "oneway" {
					var request *RequestError
					if !errors.As(err, &request) || request.SendState != NotSent {
						t.Fatalf("wrong rejection state: %v", err)
					}
				}
				if callbacks.Load() != 0 {
					t.Fatal("rejected Async called Completion")
				}
				mu.Lock()
				for i, socket := range *sockets {
					if socket.writes.Load() != before[i] {
						t.Errorf("rejected operation wrote on generation %d", i)
					}
				}
				mu.Unlock()
				select {
				case request := <-requests:
					t.Fatalf("rejected operation delivered: %s", request)
				default:
				}
				fresh, _ := client.Connection()
				if role == "server" {
					fresh, _ = server.Connection("peer")
				}
				for _, stats := range []Stats{ownerStats(r), old.Stats(), fresh.Stats()} {
					if stats.Pending != 0 || stats.AsyncSlots != 0 || stats.ResponseBytes != 0 || stats.OutboundQueueFrames != 0 || stats.OutboundQueueBytes != 0 || stats.ApplicationBytes != 0 {
						t.Fatalf("rejected operation retained credit: %+v", stats)
					}
				}
				r.beforeAdmission = nil
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				var response Response
				if role == "client" {
					response, err = client.Request(ctx, []byte("fresh"))
				} else {
					response, err = server.Request(ctx, "peer", []byte("fresh"))
				}
				if err != nil || string(response.Payload) != "fresh" || phase2Receive(t, requests) != "fresh" {
					t.Fatalf("fresh send failed: %+v %v", response, err)
				}
				phase2AwaitRegistry(t, r, func() bool {
					s := r.messages.used
					return s.Pending == 0 && s.AsyncSlots == 0 && s.ResponseBytes == 0 && s.OutboundQueueBytes == 0 && s.ApplicationBytes == 0
				})
			})
		}
	}
}

func TestPhase2AcceptedOperationsNeverMoveToReplacement(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, operation := range []string{"sync", "async", "oneway"} {
			t.Run(role+"/"+operation, func(t *testing.T) {
				gate := &generationWriteGate{entered: make(chan struct{}), release: make(chan struct{})}
				unblock := sync.OnceFunc(func() { close(gate.release) })
				defer unblock()
				client, server, _, _, requests := phase2MessagePair(t, role, gate)
				gate.enabled.Store(true)
				result := make(chan error, 1)
				admitted := make(chan error, 1)
				var callbacks atomic.Int32
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				go func() {
					done := func(_ Response, err error) { callbacks.Add(1); result <- err }
					var err error
					if role == "client" {
						switch operation {
						case "sync":
							_, err = client.Request(ctx, []byte("old"))
							result <- err
						case "async":
							err = client.RequestAsync(ctx, []byte("old"), done)
						case "oneway":
							err = client.SendOneWay([]byte("old"))
						}
					} else {
						switch operation {
						case "sync":
							_, err = server.Request(ctx, "peer", []byte("old"))
							result <- err
						case "async":
							err = server.RequestAsync(ctx, "peer", []byte("old"), done)
						case "oneway":
							err = server.SendOneWay("peer", []byte("old"))
						}
					}
					admitted <- err
				}()
				phase2Receive(t, gate.entered)
				if operation != "sync" {
					if err := phase2Receive(t, admitted); err != nil {
						t.Fatal(err)
					}
				}
				phase2ReplaceGeneration(t, client, server)
				unblock()
				if operation != "oneway" {
					err := phase2Receive(t, result)
					var request *RequestError
					if !errors.As(err, &request) || request.SendState != Unknown {
						t.Fatalf("accepted operation changed state/generation: %v", err)
					}
					if operation == "async" && callbacks.Load() != 1 {
						t.Fatal("accepted Async did not complete exactly once")
					}
				}
				select {
				case value := <-requests:
					t.Fatalf("old request replayed: %q", value)
				default:
				}
				var response Response
				var err error
				if role == "client" {
					response, err = client.Request(ctx, []byte("fresh"))
				} else {
					response, err = server.Request(ctx, "peer", []byte("fresh"))
				}
				if err != nil || string(response.Payload) != "fresh" || phase2Receive(t, requests) != "fresh" {
					t.Fatalf("replacement send failed: %v", err)
				}
				r := client.owner.connector.owner
				if role == "server" {
					r = server.owner.owner
				}
				phase2AwaitRegistry(t, r, func() bool {
					s := r.messages.used
					return s.Pending == 0 && s.AsyncSlots == 0 && s.ResponseBytes == 0 && s.OutboundQueueFrames == 0 && s.OutboundQueueBytes == 0 && s.ApplicationBytes == 0
				})
			})
		}
	}
}
