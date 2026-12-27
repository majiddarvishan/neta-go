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

func TestPhase2PublicStopAfterHandshakeBeforePublication(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role, func(t *testing.T) {
			reached, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			var bound, closed atomic.Int32
			handlers := Handlers{OnRequest: func(IncomingRequest) {}, OnBound: func(Connection) { bound.Add(1) }, OnClose: func(ConnectionInfo, error) { closed.Add(1) }}
			listener := phase2OwnerListener(t)
			if role == "server" {
				listener.wrap = func(c net.Conn) net.Conn { return publishBarrierConn{c, reached, release} }
			}
			serverCfg := ServerConfig{Listener: listener, Handlers: Handlers{OnRequest: func(IncomingRequest) {}}}
			clientCfg := ClientConfig{Address: listener.Addr().String(), SystemID: "publication", Handlers: Handlers{OnRequest: func(IncomingRequest) {}}}
			if role == "server" {
				serverCfg.Handlers = handlers
			} else {
				clientCfg.Handlers = handlers
				clientCfg.DialContext = func(ctx context.Context, n, a string) (net.Conn, error) {
					c, err := (&net.Dialer{}).DialContext(ctx, n, a)
					if err != nil {
						return nil, err
					}
					return publishBarrierConn{c, reached, release}, nil
				}
			}
			server, err := NewServer(serverCfg)
			if err != nil {
				t.Fatal(err)
			}
			client, err := NewClient(clientCfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				unblock()
				client.owner.shutdown()
				server.owner.shutdown()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := client.WaitCallbacks(ctx); err != nil {
					t.Error(err)
				}
				if err := server.WaitCallbacks(ctx); err != nil {
					t.Error(err)
				}
			})
			if err := server.Start(); err != nil {
				t.Fatal(err)
			}
			connected := make(chan error, 1)
			go func() { connected <- client.Connect(context.Background()) }()
			phase2Receive(t, reached)
			r := client.owner.connector.owner
			stop := client.Stop
			if role == "server" {
				r = server.owner.owner
				stop = server.Stop
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			stopped := make(chan error, 1)
			go func() { stopped <- stop(ctx) }()
			phase2AwaitRegistry(t, r, func() bool { return r.stopping })
			unblock()
			// Drain completion may win the cancellation race; neither outcome
			// permits publication after stopping has linearized.
			if err := phase2Receive(t, stopped); err != nil && !errors.Is(err, context.Canceled) {
				t.Fatalf("Stop: %v", err)
			}
			phase2Receive(t, connected)
			phase2AwaitRegistry(t, r, func() bool { return r.preBind == 0 && r.closeUsed == 0 && r.active == 0 })
			if bound.Load() != 0 || closed.Load() != 0 {
				t.Fatalf("unpublished generation emitted callbacks: bound=%d closed=%d", bound.Load(), closed.Load())
			}
		})
	}
}

func TestPhase2PublicDuplicateBindPreservesLiveIdentity(t *testing.T) {
	client, server, _, _, requests := phase2MessagePair(t, "server", nil)
	original, ok := server.Connection("peer")
	if !ok {
		t.Fatal("missing original")
	}
	second, err := NewClient(ClientConfig{Address: server.Addr().String(), SystemID: "peer", Handlers: Handlers{OnRequest: func(IncomingRequest) {}}})
	if err != nil {
		t.Fatal(err)
	}
	defer second.owner.shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := second.Connect(ctx); err == nil {
		t.Fatal("duplicate Bind succeeded")
	}
	current, ok := server.Connection("peer")
	if !ok || current.Info().ID != original.Info().ID || len(server.Connections()) != 1 {
		t.Fatal("duplicate changed published identity")
	}
	response, err := client.Request(ctx, []byte("original"))
	if err != nil || string(response.Payload) != "original" || phase2Receive(t, requests) != "original" {
		t.Fatalf("duplicate damaged original: %v", err)
	}
	second.owner.shutdown()
	if err := second.WaitCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestPhase2PublicCloseCallbackCreditBlocksBindBothRoles(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			var closes atomic.Int32
			echo := func(req IncomingRequest) { _ = req.Reply(req.Payload, StatusOK) }
			h := Handlers{OnRequest: echo, OnClose: func(ConnectionInfo, error) {
				if closes.Add(1) == 1 {
					close(entered)
					<-release
				}
			}}
			serverCfg := ServerConfig{ListenAddress: "127.0.0.1:0", Handlers: Handlers{OnRequest: echo}}
			if role == "server" {
				serverCfg.Handlers = h
				serverCfg.OwnerLimits.CloseSlots = 1
			}
			server, err := NewServer(serverCfg)
			if err != nil {
				t.Fatal(err)
			}
			if err := server.Start(); err != nil {
				t.Fatal(err)
			}
			clientCfg := ClientConfig{Address: server.Addr().String(), SystemID: "credits", Handlers: Handlers{OnRequest: echo}}
			if role == "client" {
				clientCfg.Handlers = h
				clientCfg.OwnerLimits.CloseSlots = 1
			}
			client, err := NewClient(clientCfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				unblock()
				client.owner.shutdown()
				server.owner.shutdown()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := client.WaitCallbacks(ctx); err != nil {
					t.Error(err)
				}
				if err := server.WaitCallbacks(ctx); err != nil {
					t.Error(err)
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := client.Connect(ctx); err != nil {
				t.Fatal(err)
			}
			phase2AwaitRegistry(t, server.owner.owner, func() bool { return server.owner.owner.active == 1 })
			conn, _ := client.Connection()
			conn.Close()
			phase2Receive(t, entered)
			phase2AwaitRegistry(t, server.owner.owner, func() bool { return server.owner.owner.active == 0 })
			if err := client.Connect(ctx); err == nil {
				t.Fatal("Bind accepted while OnClose held its only credit")
			}
			if closes.Load() != 1 {
				t.Fatal("rejected Bind emitted OnClose")
			}
			unblock()
			r := client.owner.connector.owner
			if role == "server" {
				r = server.owner.owner
			}
			phase2AwaitRegistry(t, r, func() bool { return r.closeUsed == 0 })
			phase2AwaitRegistry(t, server.owner.owner, func() bool { return len(server.owner.owner.entries) == 0 })
			if err := client.Connect(ctx); err != nil {
				t.Fatalf("credit did not recover: %v", err)
			}
			response, err := client.Request(ctx, []byte("recovered"))
			if err != nil || string(response.Payload) != "recovered" {
				t.Fatalf("fresh request: %v", err)
			}
		})
	}
}

func TestPhase2PublicDisabledReconnectNeverSchedules(t *testing.T) {
	for _, explicitTimes := range []bool{false, true} {
		t.Run(map[bool]string{false: "defaults", true: "explicit-times"}[explicitTimes], func(t *testing.T) {
			listener := phase2OwnerListener(t)
			server, err := NewServer(ServerConfig{Listener: listener, Handlers: Handlers{OnRequest: func(IncomingRequest) {}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := server.Start(); err != nil {
				t.Fatal(err)
			}
			var dials atomic.Int32
			cfg := ClientConfig{Address: listener.Addr().String(), SystemID: "disabled", Handlers: Handlers{OnRequest: func(IncomingRequest) {}}, DialContext: func(ctx context.Context, n, a string) (net.Conn, error) {
				dials.Add(1)
				return (&net.Dialer{}).DialContext(ctx, n, a)
			}}
			if explicitTimes {
				delay := 500 * time.Millisecond
				cfg.Reconnect = ReconnectConfig{Enabled: false, InitialDelay: &delay, MaxDelay: &delay}
			}
			client, err := NewClient(cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				client.owner.shutdown()
				server.owner.shutdown()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := client.WaitCallbacks(ctx); err != nil {
					t.Error(err)
				}
				if err := server.WaitCallbacks(ctx); err != nil {
					t.Error(err)
				}
			})
			if err := client.Connect(context.Background()); err != nil {
				t.Fatal(err)
			}
			phase2AwaitRegistry(t, server.owner.owner, func() bool { return server.owner.owner.active == 1 })
			// Closing the peer produces actual EOF, not an intentional local Close.
			peer, _ := server.Connection("disabled")
			peer.Close()
			r := client.owner.connector.owner
			phase2AwaitRegistry(t, r, func() bool { return r.active == 0 && r.readers == 0 && r.writers == 0 && r.timers == 0 })
			// Recovery reservation and timer creation are synchronous with finish under
			// this lock: this checks absence of scheduled work, without sleeping through
			// a guessed backoff interval.
			r.mu.Lock()
			scheduled := r.reconnects != 0 || r.messages.reconnecting || r.messages.used.ReconnectAttempts != 0
			r.mu.Unlock()
			if scheduled || dials.Load() != 1 {
				t.Fatalf("disabled recovery scheduled work; dials=%d", dials.Load())
			}
		})
	}
}
