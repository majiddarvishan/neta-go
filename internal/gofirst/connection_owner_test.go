package gofirst

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

type phase2OwnedTestListener struct {
	net.Listener
	accepts atomic.Int32
	closes  atomic.Int32
	wrap    func(net.Conn) net.Conn
}

func (l *phase2OwnedTestListener) Accept() (net.Conn, error) {
	l.accepts.Add(1)
	conn, err := l.Listener.Accept()
	if conn != nil && l.wrap != nil {
		conn = l.wrap(conn)
	}
	return conn, err
}

func (l *phase2OwnedTestListener) Close() error {
	l.closes.Add(1)
	return l.Listener.Close()
}

func phase2OwnerListener(t *testing.T) *phase2OwnedTestListener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return &phase2OwnedTestListener{Listener: listener}
}

func phase2OwnerClient(t *testing.T, cfg connectionClientConfig) *connectionClient {
	t.Helper()
	client, err := newConnectionClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		client.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.waitCallbacks(ctx); err != nil {
			t.Errorf("client not quiescent: %v", err)
		}
	})
	return client
}

func phase2OwnerServer(t *testing.T, cfg connectionServerConfig) *connectionServer {
	t.Helper()
	server, err := newConnectionServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		server.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.waitCallbacks(ctx); err != nil {
			t.Errorf("server not quiescent: %v", err)
		}
	})
	return server
}

func TestPhase2RoleConstructorsValidateBeforeIO(t *testing.T) {
	for _, tc := range []struct {
		name    string
		session int64
		owner   int64
		valid   bool
	}{
		{"session-below-frame", wire.MaxFrameSize - 1, 8 << 20, false},
		{"owner-below-frame", wire.MaxFrameSize, wire.MaxFrameSize - 1, false},
		{"both-minimum", wire.MaxFrameSize, wire.MaxFrameSize, true},
		{"owner-smaller", 8 << 20, 4 << 20, false},
		{"owner-one-below", 8 << 20, 8<<20 - 1, false},
		{"equal", 8 << 20, 8 << 20, true},
		{"owner-one-above", 8 << 20, 8<<20 + 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := SessionConfig{InboundQueueBytes: tc.session}
			owner := OwnerLimits{InboundQueueBytes: tc.owner}
			var dials atomic.Int32
			client, err := newConnectionClient(connectionClientConfig{
				Address: "unused:1", SystemID: "client", Session: session, OwnerLimits: owner,
				DialContext: func(context.Context, string, string) (net.Conn, error) {
					dials.Add(1)
					return nil, errors.New("unexpected dial")
				},
			})
			if (err == nil) != tc.valid || !tc.valid && !errors.Is(err, errInvalidConfig) || dials.Load() != 0 {
				t.Fatalf("client constructor valid=%v dials=%d error=%v", tc.valid, dials.Load(), err)
			}
			if client != nil {
				client.shutdown()
			}
			listener := phase2OwnerListener(t)
			server, err := newConnectionServer(connectionServerConfig{Listener: listener, Session: session, OwnerLimits: owner})
			if (err == nil) != tc.valid || !tc.valid && !errors.Is(err, errInvalidConfig) || listener.accepts.Load() != 0 || listener.closes.Load() != 0 {
				t.Fatalf("server constructor valid=%v accepts=%d closes=%d error=%v", tc.valid, listener.accepts.Load(), listener.closes.Load(), err)
			}
			if server != nil {
				server.shutdown()
			}
		})
	}
}

func TestPhase2RoleSpecificInvalidConfiguration(t *testing.T) {
	listener := phase2OwnerListener(t)
	for _, cfg := range []connectionServerConfig{
		{}, {ListenAddress: "127.0.0.1:0", Listener: listener},
		{Listener: listener, Versions: []protocolVersion{3}},
		{Listener: listener, MaxPreBind: -1}, {Listener: listener, MaxBound: -1},
		{Listener: listener, BindTimeout: phase2Duration(0)},
		{Listener: listener, Workers: WorkerConfig{Application: -1}},
	} {
		if _, err := newConnectionServer(cfg); !errors.Is(err, errInvalidConfig) {
			t.Fatalf("accepted invalid server: %+v error=%v", cfg, err)
		}
	}
	if listener.closes.Load() != 0 || listener.accepts.Load() != 0 {
		t.Fatal("failed constructor took listener ownership")
	}
	for _, cfg := range []connectionClientConfig{
		{}, {Address: "unused:1"},
		{Address: "unused:1", SystemID: "client", BindType: 3},
		{Address: "unused:1", SystemID: "client", ConnectTimeout: phase2Duration(0)},
		{Address: "unused:1", SystemID: "client", Reconnect: ReconnectConfig{InitialDelay: phase2Duration(0)}},
		{Address: "unused:1", SystemID: "client", Reconnect: ReconnectConfig{InitialDelay: phase2Duration(2 * time.Second), MaxDelay: phase2Duration(time.Second)}},
	} {
		if _, err := newConnectionClient(cfg); !errors.Is(err, errInvalidConfig) {
			t.Fatalf("accepted invalid client: %+v error=%v", cfg, err)
		}
	}
}

func TestPhase2ListenerOwnershipBeforeAndAfterStart(t *testing.T) {
	for _, start := range []bool{false, true} {
		t.Run(fmt.Sprint(start), func(t *testing.T) {
			listener := phase2OwnerListener(t)
			server := phase2OwnerServer(t, connectionServerConfig{Listener: listener})
			if start {
				if err := server.start(); err != nil {
					t.Fatal(err)
				}
				if err := server.start(); err == nil {
					t.Fatal("server started twice")
				}
			}
			server.shutdown()
			server.shutdown()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := server.waitCallbacks(ctx); err != nil {
				t.Fatal(err)
			}
			if listener.closes.Load() != 1 {
				t.Fatalf("owned listener closed %d times", listener.closes.Load())
			}
			accepts := listener.accepts.Load()
			if err := server.start(); err == nil || listener.accepts.Load() != accepts {
				t.Fatal("stopped instance restarted Accept")
			}
		})
	}
}

func TestPhase2AddressListenerCreatedOnlyByStart(t *testing.T) {
	server := phase2OwnerServer(t, connectionServerConfig{ListenAddress: "127.0.0.1:0"})
	if server.addr() != nil {
		t.Fatal("constructor listened eagerly")
	}
	if err := server.start(); err != nil || server.addr() == nil {
		t.Fatalf("Start failed: %v", err)
	}
	server.shutdown()
	stopped := phase2OwnerServer(t, connectionServerConfig{ListenAddress: "127.0.0.1:0"})
	stopped.shutdown()
	if err := stopped.start(); !errors.Is(err, errStopped) || stopped.addr() != nil {
		t.Fatalf("stopped instance opened a listener: %v", err)
	}
	failed := phase2OwnerServer(t, connectionServerConfig{ListenAddress: "127.0.0.1:invalid"})
	for i := 0; i < 2; i++ {
		if err := failed.start(); err == nil || errors.Is(err, errConnecting) {
			t.Fatalf("failed Listen left startup locked: %v", err)
		}
	}
}

func TestPhase2ConcurrentStartShutdownHasNoLateListener(t *testing.T) {
	for i := 0; i < 24; i++ {
		server := phase2OwnerServer(t, connectionServerConfig{ListenAddress: "127.0.0.1:0"})
		start := make(chan struct{})
		result := make(chan error, 1)
		go func() { <-start; result <- server.start() }()
		close(start)
		server.shutdown()
		if err := phase2Receive(t, result); err != nil && !errors.Is(err, errStopped) {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := server.waitCallbacks(ctx); err != nil {
			t.Fatal(err)
		}
		cancel()
		if address := server.addr(); address != nil {
			socket, err := net.DialTimeout("tcp", address.String(), time.Second)
			if err == nil {
				_ = socket.Close()
				t.Fatal("listener remained live after shutdown and quiescence")
			}
		}
	}
}

func TestPhase2ClientLookupUsesPublicationBeforeConnectReturns(t *testing.T) {
	visible := make(chan bool, 1)
	var client *connectionClient
	client = phase2OwnerClient(t, connectionClientConfig{
		Address: "unused:1", SystemID: "peer",
		Handlers: connectionHandlers{onBound: func(conn connection) {
			current, ok := client.connection()
			visible <- ok && current.info().ID == conn.info().ID
		}},
	})
	entry := phase2Entry(t, client.connector.owner)
	if _, ok := client.connection(); ok {
		t.Fatal("binding generation appeared as bound")
	}
	conn := phase2Publish(t, entry, "server")
	if !phase2Receive(t, visible) {
		t.Fatal("OnBound could not look up its published generation before Connect stored its return value")
	}
	conn.close()
	if _, ok := client.connection(); ok {
		t.Fatal("closed generation remained visible")
	}
}

func TestPhase2RoleOwnersLiveGenerationsAndSettings(t *testing.T) {
	for _, version := range []protocolVersion{version1, version2} {
		for _, direction := range []connectionBindMode{connectionBiDirectional, connectionUniDirectional} {
			t.Run(fmt.Sprintf("V%d/direction%d", version, direction), func(t *testing.T) {
				serverBound, clientBound := make(chan connection, 2), make(chan connection, 2)
				serverClosed, clientClosed := make(chan connectionInfo, 2), make(chan connectionInfo, 2)
				server := phase2OwnerServer(t, connectionServerConfig{
					ListenAddress: "127.0.0.1:0", Session: SessionConfig{InboundQueueBytes: 8 << 20},
					OwnerLimits: OwnerLimits{InboundQueueBytes: 8 << 20}, MaxBound: 8,
					Handlers: connectionHandlers{onBound: func(c connection) { serverBound <- c }, onClose: func(i connectionInfo, _ error) { serverClosed <- i }},
				})
				if err := server.start(); err != nil {
					t.Fatal(err)
				}
				client := phase2OwnerClient(t, connectionClientConfig{
					Address: server.addr().String(), SystemID: "client", Version: version, BindType: direction,
					Handlers: connectionHandlers{onBound: func(c connection) { clientBound <- c }, onClose: func(i connectionInfo, _ error) { clientClosed <- i }},
				})
				var old connection
				for generation := 0; generation < 2; generation++ {
					if err := client.connect(context.Background()); err != nil {
						t.Fatal(err)
					}
					s, c := phase2Receive(t, serverBound), phase2Receive(t, clientBound)
					current, ok := client.connection()
					lookup, found := server.connection("client")
					infos := server.connections()
					if !ok || !found || len(infos) != 1 || current.info().ID != c.info().ID || lookup.info().ID != s.info().ID || infos[0].ID != s.info().ID || s.info().Peer.Version != version {
						t.Fatal("published generation not visible through owner lookups")
					}
					if generation != 0 {
						old.close()
						if s.info().ID == old.info().ID || s.info().State != "bound" {
							t.Fatal("old handle affected replacement")
						}
					}
					old = s
					c.close()
					if phase2Receive(t, clientClosed).ID != c.info().ID || phase2Receive(t, serverClosed).ID != s.info().ID {
						t.Fatal("EOF close callback changed generation identity")
					}
					phase2AwaitRegistry(t, client.connector.owner, func() bool { return client.connector.owner.preBind == 0 })
					phase2AwaitRegistry(t, server.owner, func() bool { return server.owner.preBind == 0 })
				}
				if _, ok := client.connection(); ok || len(server.connections()) != 0 {
					t.Fatal("closed generation remained visible")
				}
			})
		}
	}
}

func phase2ControlPeer(t *testing.T, role string, session SessionConfig, wrap func(net.Conn) net.Conn, onBound func(connection), onClose func(connectionInfo, error)) (net.Conn, *bindRegistry, connection) {
	t.Helper()
	bound := make(chan connection, 1)
	handlers := connectionHandlers{onBound: func(conn connection) {
		bound <- conn
		if onBound != nil {
			onBound(conn)
		}
	}, onClose: onClose}
	listener := phase2OwnerListener(t)
	var peer net.Conn
	var owner *bindRegistry
	if role == "server" {
		listener.wrap = wrap
		server := phase2OwnerServer(t, connectionServerConfig{Listener: listener, Session: session, Handlers: handlers})
		owner = server.owner
		if err := server.start(); err != nil {
			t.Fatal(err)
		}
		var err error
		peer, err = net.DialTimeout("tcp", server.addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = peer.Close() })
		phase2SendBind(t, peer, version2, "raw-peer")
		if _, err := readBind(peer, wire.CommandBindResponse); err != nil {
			t.Fatal(err)
		}
	} else {
		accepted := make(chan net.Conn, 1)
		errors := make(chan error, 1)
		go func() {
			socket, err := listener.Accept()
			if err == nil {
				_ = socket.SetDeadline(time.Now().Add(5 * time.Second))
				err = phase2AnswerClient(socket, version2, wire.BindBiDirectional)
			}
			accepted <- socket
			errors <- err
		}()
		client := phase2OwnerClient(t, connectionClientConfig{
			Address: listener.Addr().String(), SystemID: "client", Session: session, Handlers: handlers,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				socket, err := (&net.Dialer{}).DialContext(ctx, network, address)
				if socket != nil && wrap != nil {
					socket = wrap(socket)
				}
				return socket, err
			},
		})
		owner = client.connector.owner
		if err := client.connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		peer = phase2Receive(t, accepted)
		if peer != nil {
			t.Cleanup(func() { _ = peer.Close() })
		}
		if err := phase2Receive(t, errors); err != nil {
			t.Fatal(err)
		}
	}
	return peer, owner, phase2Receive(t, bound)
}

type phase2ClosingListener struct {
	net.Listener
	entered chan struct{}
	release chan struct{}
}

func (l *phase2ClosingListener) Close() error {
	close(l.entered)
	<-l.release
	return l.Listener.Close()
}

func TestPhase2WaitIncludesUnstartedListenerClose(t *testing.T) {
	listener := &phase2ClosingListener{phase2OwnerListener(t), make(chan struct{}), make(chan struct{})}
	unblock := sync.OnceFunc(func() { close(listener.release) })
	defer unblock()
	server := phase2OwnerServer(t, connectionServerConfig{Listener: listener})
	stopped := make(chan struct{})
	go func() { server.shutdown(); close(stopped) }()
	phase2Receive(t, listener.entered)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := server.waitCallbacks(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("quiescence completed before listener.Close: %v", err)
	}
	unblock()
	phase2Receive(t, stopped)
	if err := server.waitCallbacks(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestPhase2EqualOwnerByteLimitsDoNotReserveSessionSum(t *testing.T) {
	bound := make(chan connection, 2)
	server := phase2OwnerServer(t, connectionServerConfig{
		ListenAddress: "127.0.0.1:0", MaxBound: 2,
		Session: SessionConfig{InboundQueueBytes: 8 << 20}, OwnerLimits: OwnerLimits{InboundQueueBytes: 8 << 20},
		Handlers: connectionHandlers{onBound: func(conn connection) { bound <- conn }},
	})
	if err := server.start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		client := phase2OwnerClient(t, connectionClientConfig{Address: server.addr().String(), SystemID: fmt.Sprintf("peer-%d", i)})
		if err := client.connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		phase2Receive(t, bound)
	}
	if len(server.connections()) != 2 {
		t.Fatal("equal byte limits incorrectly capped bound session count")
	}
}

func TestPhase2RoleConstructorsCopyBindingAndSettings(t *testing.T) {
	versions := []protocolVersion{version1}
	peers := map[string]bool{"peer": true}
	binding, idle, assembly := time.Second, 2*time.Second, 3*time.Second
	server := phase2OwnerServer(t, connectionServerConfig{
		ListenAddress: "127.0.0.1:0", Versions: versions, BusyPeers: peers, BindTimeout: &binding,
		Session: SessionConfig{FrameAssemblyTimeout: &assembly}, Workers: WorkerConfig{IdleTimeout: &idle},
	})
	client := phase2OwnerClient(t, connectionClientConfig{
		Address: "unused:1", SystemID: "peer", ConnectTimeout: &binding, BindTimeout: &binding,
		Session: SessionConfig{FrameAssemblyTimeout: &assembly}, Workers: WorkerConfig{IdleTimeout: &idle},
		Reconnect: ReconnectConfig{InitialDelay: &binding, MaxDelay: &idle},
	})
	versions[0], peers["peer"] = version2, false
	binding, idle, assembly = 0, 0, 0
	if server.binding.versions[0] != version1 || !server.binding.busyPeers["peer"] || server.binding.bindTimeout != time.Second || *server.settings.session.FrameAssemblyTimeout != 3*time.Second || server.owner.applicationIdle != 2*time.Second {
		t.Fatal("server retained mutable input")
	}
	if client.connector.config.connectTimeout != time.Second || client.connector.config.bindTimeout != time.Second || *client.settings.session.FrameAssemblyTimeout != 3*time.Second || *client.settings.reconnect.InitialDelay != time.Second || *client.settings.reconnect.MaxDelay != 2*time.Second || client.settings.reconnect.Enabled {
		t.Fatal("client retained mutable input or enabled reconnect implicitly")
	}
}

func TestPhase2RejectedRoleBindHasNoCallbacks(t *testing.T) {
	var callbacks atomic.Int32
	handlers := connectionHandlers{onBound: func(connection) { callbacks.Add(1) }, onClose: func(connectionInfo, error) { callbacks.Add(1) }}
	server := phase2OwnerServer(t, connectionServerConfig{
		ListenAddress: "127.0.0.1:0", ValidateBind: func(context.Context, bindInfo) error { return errBindRejected }, Handlers: handlers,
	})
	if err := server.start(); err != nil {
		t.Fatal(err)
	}
	client := phase2OwnerClient(t, connectionClientConfig{Address: server.addr().String(), SystemID: "peer", Handlers: handlers})
	if err := client.connect(context.Background()); !errors.Is(err, errBindRejected) {
		t.Fatalf("Bind unexpectedly accepted: %v", err)
	}
	server.shutdown()
	client.shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.waitCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	if err := client.waitCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	if callbacks.Load() != 0 {
		t.Fatalf("rejected Bind delivered %d callbacks", callbacks.Load())
	}
}

func TestPhase2BoundControlsContinueDuringBlockedOnBound(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role, func(t *testing.T) {
			release, entered := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			closed := make(chan connectionInfo, 1)
			peer, owner, conn := phase2ControlPeer(t, role, SessionConfig{}, nil, func(connection) { close(entered); <-release }, func(info connectionInfo, _ error) { closed <- info })
			phase2Receive(t, entered)
			for _, command := range []wire.CommandID{wire.CommandEnquireLinkRequest, wire.CommandEnquireLinkRequest, wire.CommandUnbindRequest} {
				request, err := wire.EncodeFrame(command, wire.StatusOK, 123, nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := writeBind(peer, request); err != nil {
					t.Fatal(err)
				}
				var bytes [wire.HeaderSize]byte
				if _, err := io.ReadFull(peer, bytes[:]); err != nil {
					t.Fatal(err)
				}
				header, err := wire.ParseHeader(bytes[:])
				if err != nil || header.Command != command|0x80 || header.Sequence != 123 || header.Length != wire.HeaderSize {
					t.Fatalf("control response=%+v error=%v", header, err)
				}
			}
			if phase2Receive(t, closed).ID != conn.info().ID {
				t.Fatal("Unbind closed another generation")
			}
			owner.stop()
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if err := owner.waitQuiescent(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("callback wait completed early: %v", err)
			}
			unblock()
		})
	}
}
