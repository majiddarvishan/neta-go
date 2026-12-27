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

type bindResult struct {
	conn connection
	err  error
}

func phase2ServerConfig(t *testing.T, validate func(context.Context, bindInfo) error) serverBindConfig {
	t.Helper()
	cfg, err := newServerBindConfig(nil, nil, nil, validate)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func phase2ClientConfig(t *testing.T, version protocolVersion, dial func(context.Context, string, string) (net.Conn, error)) clientBindConfig {
	t.Helper()
	cfg, err := newClientBindConfig("test-peer:1", "client", version, wire.BindBiDirectional, false, nil, nil, dial)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func phase2Serve(t *testing.T, r *bindRegistry, socket net.Conn, cfg serverBindConfig) (*bindEntry, <-chan bindResult) {
	t.Helper()
	e, err := r.begin(context.Background(), socket, cfg.bindTimeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.releaseProducer)
	result := make(chan bindResult, 1)
	go func() {
		conn, err := bindServer(e, cfg)
		e.releaseProducer()
		result <- bindResult{conn, err}
	}()
	return e, result
}

func phase2SendBind(t *testing.T, peer net.Conn, version protocolVersion, name string) {
	t.Helper()
	if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	encode := wire.EncodeBindRequestV2
	if version == version1 {
		encode = wire.EncodeBindRequest
	}
	frame, err := encode(0xffffffff, wire.Bind{Type: wire.BindBiDirectional, SystemID: name})
	if err != nil {
		t.Fatal(err)
	}
	if err := writeBind(peer, frame); err != nil {
		t.Fatal(err)
	}
}

func phase2AnswerClient(peer net.Conn, version protocolVersion, direction wire.BindType) error {
	frame, err := readBind(peer, wire.CommandBindRequest)
	if err != nil {
		return err
	}
	encode := wire.EncodeBindResponseV2
	if version == version1 {
		encode = wire.EncodeBindResponse
	}
	response, err := encode(frame.Header.Sequence, wire.StatusOK, wire.Bind{Type: direction, SystemID: "server"})
	if err != nil {
		return err
	}
	return writeBind(peer, response)
}

func TestPhase2LiveBindBothRolesAndVersions(t *testing.T) {
	for _, version := range []protocolVersion{version1, version2} {
		t.Run(fmt.Sprintf("V%d", version), func(t *testing.T) {
			serverOwner := phase2Registry(t, bindLimits{}, true)
			clientOwner := phase2Registry(t, bindLimits{}, true)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			serverResult := make(chan bindResult, 1)
			cfg := phase2ServerConfig(t, nil)
			cfg.busyPeers["client"] = true
			go func() {
				socket, err := listener.Accept()
				if err != nil {
					serverResult <- bindResult{err: err}
					return
				}
				e, err := serverOwner.begin(context.Background(), socket, cfg.bindTimeout)
				if err != nil {
					serverResult <- bindResult{err: err}
					return
				}
				conn, err := bindServer(e, cfg)
				e.releaseProducer()
				if err == nil && !e.busyAgreed {
					err = errors.New("per-peer Busy agreement was not attached to generation")
				}
				serverResult <- bindResult{conn, err}
			}()
			clientCfg := phase2ClientConfig(t, version, nil)
			clientCfg.address = listener.Addr().String()
			client := connector{owner: clientOwner, config: clientCfg}
			conn, err := client.connect(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			server := phase2Receive(t, serverResult)
			if server.err != nil || conn.info().Peer.Version != version || server.conn.info().Peer.Version != version || server.conn.info().Peer.SystemID != "client" {
				t.Fatalf("Bind result client=%+v server=%+v error=%v", conn.info(), server.conn.info(), server.err)
			}
			if _, err := client.connect(context.Background()); !errors.Is(err, errDuplicate) {
				t.Fatalf("active Client accepted a second connection: %v", err)
			}
			phase2Counts(t, clientOwner, 0, 1, 1)
			phase2Counts(t, serverOwner, 0, 1, 1)
		})
	}
}

type publishBarrierConn struct {
	net.Conn
	reached chan struct{}
	release chan struct{}
}

func (c publishBarrierConn) SetDeadline(deadline time.Time) error {
	if deadline.IsZero() {
		close(c.reached)
		<-c.release
	}
	return c.Conn.SetDeadline(deadline)
}

func TestPhase2StopAfterHandshakeBeforePublication(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role, func(t *testing.T) {
			r := phase2Registry(t, bindLimits{closeSlots: 1}, true)
			socket, peer := net.Pipe()
			defer peer.Close()
			barrier := publishBarrierConn{socket, make(chan struct{}), make(chan struct{})}
			result := make(chan bindResult, 1)
			if role == "server" {
				_, serverResult := phase2Serve(t, r, barrier, phase2ServerConfig(t, nil))
				phase2SendBind(t, peer, version2, "client")
				response, err := readBind(peer, wire.CommandBindResponse)
				if err != nil || response.Header.Status != wire.StatusOK {
					t.Fatalf("Bind response=%+v error=%v", response, err)
				}
				go func() { result <- <-serverResult }()
			} else {
				cfg := phase2ClientConfig(t, version2, func(context.Context, string, string) (net.Conn, error) { return barrier, nil })
				client := connector{owner: r, config: cfg}
				go func() {
					conn, err := client.connect(context.Background())
					result <- bindResult{conn, err}
				}()
				if err := phase2AnswerClient(peer, version2, wire.BindBiDirectional); err != nil {
					t.Fatal(err)
				}
			}
			phase2Receive(t, barrier.reached)
			r.stop()
			close(barrier.release)
			got := phase2Receive(t, result)
			if got.err == nil || got.conn.handle != nil {
				t.Fatal("late handshake published a connection after Stop")
			}
			phase2Counts(t, r, 0, 0, 0)
		})
	}
}

func TestPhase2SlowValidatorCannotOutliveCapacity(t *testing.T) {
	r := phase2Registry(t, bindLimits{maxPreBind: 1}, true)
	entered, release := make(chan context.Context, 1), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	cfg := phase2ServerConfig(t, func(ctx context.Context, info bindInfo) error {
		_, _ = r.connection(info.SystemID)
		entered <- ctx
		<-release
		return nil
	})
	socket, peer := net.Pipe()
	defer peer.Close()
	entry, result := phase2Serve(t, r, socket, cfg)
	phase2SendBind(t, peer, version2, "slow")
	validationCtx := phase2Receive(t, entered)
	r.stop()
	phase2Receive(t, validationCtx.Done())
	phase2Receive(t, entry.done)
	phase2Counts(t, r, 1, 0, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.waitQuiescent(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("quiescence ignored live validator: %v", err)
	}
	unblock()
	if got := phase2Receive(t, result); got.err == nil || got.conn.handle != nil {
		t.Fatal("late validator published after Stop")
	}
	phase2Counts(t, r, 0, 0, 0)
}

func TestPhase2TimedOutValidatorKeepsSlotUntilReturn(t *testing.T) {
	r := phase2Registry(t, bindLimits{maxPreBind: 1}, false)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	cfg := phase2ServerConfig(t, func(context.Context, bindInfo) error {
		close(entered)
		<-release
		return nil
	})
	cfg.bindTimeout = 100 * time.Millisecond
	socket, peer := net.Pipe()
	defer peer.Close()
	entry, result := phase2Serve(t, r, socket, cfg)
	phase2SendBind(t, peer, version2, "slow")
	phase2Receive(t, entered)
	phase2Receive(t, entry.done)
	phase2Counts(t, r, 1, 0, 0)
	other, otherPeer := net.Pipe()
	defer otherPeer.Close()
	if _, err := r.begin(context.Background(), other, time.Second); !errors.Is(err, errCapacity) {
		t.Fatalf("created work on live timed-out validator's credit: %v", err)
	}
	unblock()
	if got := phase2Receive(t, result); got.err == nil {
		t.Fatal("expired validator published")
	}
	phase2Counts(t, r, 0, 0, 0)
	phase2Publish(t, phase2Entry(t, r), "fresh")
}

type failBindWriteConn struct{ net.Conn }

func (c failBindWriteConn) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestPhase2FailedBindWriteReturnsReservedCredit(t *testing.T) {
	r := phase2Registry(t, bindLimits{closeSlots: 1}, true)
	socket, peer := net.Pipe()
	defer peer.Close()
	_, result := phase2Serve(t, r, failBindWriteConn{socket}, phase2ServerConfig(t, nil))
	phase2SendBind(t, peer, version2, "peer")
	if got := phase2Receive(t, result); !errors.Is(got.err, io.ErrClosedPipe) {
		t.Fatalf("write failure=%v", got.err)
	}
	phase2Counts(t, r, 0, 0, 0)
	phase2Publish(t, phase2Entry(t, r), "peer")
}

func TestPhase2CustomDialReturningAfterStopIsClosed(t *testing.T) {
	r := phase2Registry(t, bindLimits{}, false)
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	socket, peer := net.Pipe()
	defer peer.Close()
	cfg := phase2ClientConfig(t, version2, func(ctx context.Context, _, _ string) (net.Conn, error) {
		entered <- ctx
		<-release
		return socket, nil
	})
	client := connector{owner: r, config: cfg}
	result := make(chan error, 1)
	go func() { _, err := client.connect(context.Background()); result <- err }()
	dialCtx := phase2Receive(t, entered)
	if _, err := client.connect(context.Background()); !errors.Is(err, errConnecting) {
		t.Fatalf("second Dial was not rejected: %v", err)
	}
	r.stop()
	phase2Receive(t, dialCtx.Done())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.waitQuiescent(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("quiescence ignored custom Dial in progress")
	}
	unblock()
	if err := phase2Receive(t, result); err == nil {
		t.Fatal("late Dial succeeded")
	}
	if _, err := socket.Write([]byte("x")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("late socket was not closed: %v", err)
	}
	phase2Counts(t, r, 0, 0, 0)
}

func TestPhase2CloseCreditExhaustionRejectsBindInBothRoles(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		t.Run(role, func(t *testing.T) {
			r := phase2Registry(t, bindLimits{closeSlots: 1}, true)
			phase2Publish(t, phase2Entry(t, r), "old").close()
			event, err := r.takeClose(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(event.complete)
			socket, peer := net.Pipe()
			defer peer.Close()
			var result <-chan bindResult
			if role == "server" {
				_, result = phase2Serve(t, r, socket, phase2ServerConfig(t, nil))
				phase2SendBind(t, peer, version2, "new")
				response, err := readBind(peer, wire.CommandBindResponse)
				if err != nil || response.Header.Status != wire.StatusFailed {
					t.Fatalf("no failed Bind response: %+v %v", response, err)
				}
			} else {
				cfg := phase2ClientConfig(t, version2, func(context.Context, string, string) (net.Conn, error) { return socket, nil })
				client := connector{owner: r, config: cfg}
				completed := make(chan bindResult, 1)
				result = completed
				go func() { conn, err := client.connect(context.Background()); completed <- bindResult{conn, err} }()
				if err := phase2AnswerClient(peer, version2, wire.BindBiDirectional); err != nil {
					t.Fatal(err)
				}
			}
			if got := phase2Receive(t, result); !errors.Is(got.err, errCapacity) || got.conn.handle != nil {
				t.Fatalf("Bind admitted without OnClose credit: %+v", got)
			}
			phase2Counts(t, r, 0, 0, 1)
			event.complete()
			phase2Publish(t, phase2Entry(t, r), "new")
		})
	}
}

func TestPhase2BindValidatorRejectsWithoutPublication(t *testing.T) {
	r := phase2Registry(t, bindLimits{}, true)
	rejected := errors.New("not an approved peer")
	cfg := phase2ServerConfig(t, func(context.Context, bindInfo) error { return rejected })
	socket, peer := net.Pipe()
	defer peer.Close()
	_, result := phase2Serve(t, r, socket, cfg)
	phase2SendBind(t, peer, version2, "rejected")
	frame, err := readBind(peer, wire.CommandBindResponse)
	if err != nil || frame.Header.Sequence != 0xffffffff || frame.Header.Status != wire.StatusFailed {
		t.Fatalf("failed Bind frame=%+v error=%v", frame, err)
	}
	if got := phase2Receive(t, result); !errors.Is(got.err, rejected) || !errors.Is(got.err, errBindRejected) || got.conn.handle != nil {
		t.Fatalf("rejection did not preserve cause or published: %+v", got)
	}
	phase2Counts(t, r, 0, 0, 0)
}

func TestPhase2BindHeaderRejectedBeforeBodyAllocation(t *testing.T) {
	for _, header := range [][]byte{
		{0, 0, 0, 32, 1, 0, 0, 0, 0, 1},
		{0xff, 0xff, 0xff, 0xff, 1, 0, 0, 0, 0, 1},
		{0, 0, 0, 10, 1, 0, 0, 0, 0, 0},
		{0, 0, 0, 10, 2, 0, 0, 0, 0, 1},
		{0, 0, 0, 10, 1, 0xfe, 0, 0, 0, 1},
	} {
		t.Run(fmt.Sprintf("%x", header), func(t *testing.T) {
			r := phase2Registry(t, bindLimits{}, true)
			socket, peer := net.Pipe()
			defer peer.Close()
			_, result := phase2Serve(t, r, socket, phase2ServerConfig(t, nil))
			if err := writeBind(peer, header); err != nil {
				t.Fatal(err)
			}
			if got := phase2Receive(t, result); !errors.Is(got.err, errProtocol) {
				t.Fatalf("invalid Bind header result=%v", got.err)
			}
			phase2Counts(t, r, 0, 0, 0)
		})
	}
}

func TestPhase2CanceledConnectDoesNotDial(t *testing.T) {
	r := phase2Registry(t, bindLimits{}, false)
	cfg := phase2ClientConfig(t, version2, func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("Dial started for canceled Context")
		return nil, nil
	})
	client := connector{owner: r, config: cfg}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.connect(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Connect error=%v", err)
	}
	r.stop()
	if _, err := client.connect(context.Background()); !errors.Is(err, errStopped) {
		t.Fatalf("stopped Client started Dial: %v", err)
	}
}

type phase2AcceptError struct{ temporary bool }

func (e phase2AcceptError) Error() string   { return "accept failure" }
func (e phase2AcceptError) Timeout() bool   { return false }
func (e phase2AcceptError) Temporary() bool { return e.temporary }

type phase2Listener struct {
	calls  atomic.Int32
	accept func() (net.Conn, error)
	closed chan struct{}
	once   sync.Once
}

func (l *phase2Listener) Accept() (net.Conn, error) {
	l.calls.Add(1)
	return l.accept()
}
func (l *phase2Listener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}
func (l *phase2Listener) Addr() net.Addr { return &net.TCPAddr{} }

func TestPhase2AcceptErrorAndStop(t *testing.T) {
	for _, temporary := range []bool{false, true} {
		t.Run(fmt.Sprintf("temporary=%v", temporary), func(t *testing.T) {
			r := phase2Registry(t, bindLimits{}, false)
			entered := make(chan struct{}, 2)
			listener := &phase2Listener{closed: make(chan struct{})}
			listener.accept = func() (net.Conn, error) {
				entered <- struct{}{}
				if listener.calls.Load() == 1 {
					return nil, phase2AcceptError{temporary}
				}
				<-listener.closed
				return nil, net.ErrClosed
			}
			result := make(chan error, 1)
			cfg := phase2ServerConfig(t, nil)
			go func() {
				result <- runAccept(r, listener, cfg, func(connection) { t.Error("unexpected publication") })
			}()
			phase2Receive(t, entered)
			if temporary {
				phase2Receive(t, entered)
				r.stop()
				if err := phase2Receive(t, result); err != nil || listener.calls.Load() != 2 {
					t.Fatalf("temporary error retried incorrectly: calls=%d error=%v", listener.calls.Load(), err)
				}
			} else if err := phase2Receive(t, result); err == nil || listener.calls.Load() != 1 {
				t.Fatalf("fatal Accept did not terminate: calls=%d error=%v", listener.calls.Load(), err)
			}
		})
	}
}

func TestPhase2AcceptedSocketAfterStopIsClosed(t *testing.T) {
	r := phase2Registry(t, bindLimits{}, false)
	entered := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	socket, peer := net.Pipe()
	defer peer.Close()
	listener := &phase2Listener{closed: make(chan struct{})}
	listener.accept = func() (net.Conn, error) {
		close(entered)
		<-release
		return socket, nil
	}
	result := make(chan error, 1)
	cfg := phase2ServerConfig(t, nil)
	go func() {
		result <- runAccept(r, listener, cfg, func(connection) { t.Error("late accepted socket published") })
	}()
	phase2Receive(t, entered)
	r.stop()
	unblock()
	if err := phase2Receive(t, result); err != nil {
		t.Fatal(err)
	}
	if _, err := socket.Write(nil); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("late accepted socket was not closed: %v", err)
	}
}
