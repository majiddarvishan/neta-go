package phase2_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	neta "github.com/majiddarvishan/neta-go"
)

func configEcho(req neta.IncomingRequest) { _ = req.Reply(req.Payload, neta.StatusOK) }

func durationPointer(value time.Duration) *time.Duration { return &value }

func configStop(t *testing.T, stop func(context.Context) error, wait func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := stop(ctx); err != nil {
		t.Errorf("Stop: %v", err)
	}
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer waitCancel()
	if err := wait(waitCtx); err != nil {
		t.Errorf("WaitCallbacks: %v", err)
	}
}

func configReceive[T any](t *testing.T, values <-chan T) T {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("public configuration operation did not finish")
		var zero T
		return zero
	}
}

func TestPhase2PublicRoleConfigCompilation(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		body   string
		valid  bool
		marker string
	}{
		{
			name: "valid-role-and-shared-types", valid: true,
			body: `
func construct() {
 session := neta.SessionConfig{}
 owner := neta.OwnerLimits{}
 client := neta.ClientConfig{Address: "127.0.0.1:1", SystemID: "client", Session: session, OwnerLimits: owner, Reconnect: neta.ReconnectConfig{}}
 server := neta.ServerConfig{ListenAddress: "127.0.0.1:0", Session: session, OwnerLimits: owner}
 _, _ = neta.NewClient(client)
 _, _ = neta.NewServer(server)
}
`,
		},
		{"server-config-to-client", `func construct() { _, _ = neta.NewClient(neta.ServerConfig{}) }`, false, "cannot use"},
		{"client-config-to-server", `func construct() { _, _ = neta.NewServer(neta.ClientConfig{}) }`, false, "cannot use"},
		{"server-has-no-reconnect", `var _ = neta.ServerConfig{Reconnect: neta.ReconnectConfig{}}`, false, "unknown field Reconnect"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			module := "module phase2fixture\n\ngo 1.23\n\nrequire github.com/majiddarvishan/neta-go v0.0.0\nreplace github.com/majiddarvishan/neta-go => " + filepath.ToSlash(root) + "\n"
			if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(module), 0o600); err != nil {
				t.Fatal(err)
			}
			source := "package phase2fixture\nimport neta \"github.com/majiddarvishan/neta-go\"\n" + tc.body
			if err := os.WriteFile(filepath.Join(dir, "config_test.go"), []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "go", "test", "-run=^$", ".")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local")
			output, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("compile fixture timed out: %s", output)
			}
			if tc.valid {
				if err != nil {
					t.Fatalf("positive fixture did not compile: %v\n%s", err, output)
				}
			} else if err == nil || !strings.Contains(string(output), tc.marker) {
				t.Fatalf("negative fixture did not fail for the expected type error: %v\n%s", err, output)
			}
		})
	}
}

type configListener struct {
	net.Listener
	accepts atomic.Int32
	closes  atomic.Int32
	wrap    func(net.Conn) net.Conn
}

func (l *configListener) Accept() (net.Conn, error) {
	l.accepts.Add(1)
	conn, err := l.Listener.Accept()
	if conn != nil && l.wrap != nil {
		conn = l.wrap(conn)
	}
	return conn, err
}

func (l *configListener) Close() error {
	l.closes.Add(1)
	return l.Listener.Close()
}

func configListen(t *testing.T) *configListener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return &configListener{Listener: listener}
}

func TestPhase2PublicInboundByteValidationBeforeIO(t *testing.T) {
	for _, tc := range []struct {
		name    string
		session int64
		owner   int64
		valid   bool
		field   string
	}{
		{"session-below-frame", 1<<20 - 1, 8 << 20, false, "Session.InboundQueueBytes"},
		{"owner-below-frame", 1 << 20, 1<<20 - 1, false, "OwnerLimits.InboundQueueBytes"},
		{"both-frame-minimum", 1 << 20, 1 << 20, true, ""},
		{"owner-smaller", 8 << 20, 4 << 20, false, "OwnerLimits.InboundQueueBytes"},
		{"owner-one-below", 8 << 20, 8<<20 - 1, false, "OwnerLimits.InboundQueueBytes"},
		{"equal", 8 << 20, 8 << 20, true, ""},
		{"owner-one-above", 8 << 20, 8<<20 + 1, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := neta.SessionConfig{InboundQueueBytes: tc.session}
			owner := neta.OwnerLimits{InboundQueueBytes: tc.owner}
			var dials atomic.Int32
			client, clientErr := neta.NewClient(neta.ClientConfig{
				Address: "not-dialed:1", SystemID: "client", Session: session, OwnerLimits: owner,
				Handlers: neta.Handlers{OnRequest: configEcho},
				DialContext: func(context.Context, string, string) (net.Conn, error) {
					dials.Add(1)
					return nil, errors.New("unexpected DialContext")
				},
			})
			if (clientErr == nil) != tc.valid || !tc.valid && (!errors.Is(clientErr, neta.ErrInvalidConfig) || !strings.Contains(clientErr.Error(), tc.field)) || dials.Load() != 0 {
				t.Fatalf("NewClient valid=%v dials=%d error=%v", tc.valid, dials.Load(), clientErr)
			}
			if client != nil {
				configStop(t, client.Stop, client.WaitCallbacks)
			}
			listener := configListen(t)
			server, serverErr := neta.NewServer(neta.ServerConfig{
				Listener: listener, Session: session, OwnerLimits: owner,
				Handlers: neta.Handlers{OnRequest: configEcho},
			})
			if (serverErr == nil) != tc.valid || !tc.valid && (!errors.Is(serverErr, neta.ErrInvalidConfig) || !strings.Contains(serverErr.Error(), tc.field)) || listener.accepts.Load() != 0 || listener.closes.Load() != 0 {
				t.Fatalf("NewServer valid=%v accepts=%d closes=%d error=%v", tc.valid, listener.accepts.Load(), listener.closes.Load(), serverErr)
			}
			if server != nil {
				configStop(t, server.Stop, server.WaitCallbacks)
				if listener.closes.Load() != 1 {
					t.Fatalf("successful constructor did not own listener: closes=%d", listener.closes.Load())
				}
			}
		})
	}
}

func TestPhase2PublicReconnectValidationIndependentOfEnabled(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%v", enabled), func(t *testing.T) {
			for _, tc := range []struct {
				name         string
				initial, max *time.Duration
				valid        bool
			}{
				{"defaults", nil, nil, true},
				{"equal", durationPointer(500 * time.Millisecond), durationPointer(500 * time.Millisecond), true},
				{"smaller", durationPointer(250 * time.Millisecond), durationPointer(500 * time.Millisecond), true},
				{"reversed", durationPointer(2 * time.Second), durationPointer(time.Second), false},
				{"only-max-below-default", nil, durationPointer(500 * time.Millisecond), false},
				{"only-initial-above-default", durationPointer(31 * time.Second), nil, false},
				{"initial-zero", durationPointer(0), durationPointer(10 * time.Second), false},
				{"max-zero", durationPointer(2 * time.Second), durationPointer(0), false},
				{"both-zero", durationPointer(0), durationPointer(0), false},
				{"initial-minus-nanosecond", durationPointer(-1), durationPointer(10 * time.Second), false},
				{"max-minus-nanosecond", durationPointer(2 * time.Second), durationPointer(-1), false},
				{"both-minus-nanosecond", durationPointer(-1), durationPointer(-1), false},
				{"initial-minus-second", durationPointer(-time.Second), durationPointer(10 * time.Second), false},
				{"max-minus-second", durationPointer(2 * time.Second), durationPointer(-time.Second), false},
				{"both-minus-second", durationPointer(-time.Second), durationPointer(-time.Second), false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var dials atomic.Int32
					client, err := neta.NewClient(neta.ClientConfig{
						Address: "not-dialed:1", SystemID: "client", Handlers: neta.Handlers{OnRequest: configEcho},
						Reconnect: neta.ReconnectConfig{Enabled: enabled, InitialDelay: tc.initial, MaxDelay: tc.max},
						DialContext: func(context.Context, string, string) (net.Conn, error) {
							dials.Add(1)
							return nil, errors.New("unexpected DialContext")
						},
					})
					if (err == nil) != tc.valid || !tc.valid && !errors.Is(err, neta.ErrInvalidConfig) || dials.Load() != 0 {
						t.Fatalf("reconnect validation valid=%v dials=%d error=%v", tc.valid, dials.Load(), err)
					}
					if client != nil {
						configStop(t, client.Stop, client.WaitCallbacks)
					}
				})
			}
		})
	}
}

type configDeadline struct {
	readFinished, observed, deadline time.Time
}

type configDeadlineConn struct {
	net.Conn
	mu       sync.Mutex
	lastRead time.Time
	reads    chan configDeadline
	writes   chan configDeadline
}

func (c *configDeadlineConn) Read(bytes []byte) (int, error) {
	n, err := c.Conn.Read(bytes)
	c.mu.Lock()
	c.lastRead = time.Now()
	c.mu.Unlock()
	return n, err
}

func (c *configDeadlineConn) record(deadline time.Time, channel chan configDeadline) {
	if !deadline.IsZero() {
		c.mu.Lock()
		observation := configDeadline{c.lastRead, time.Now(), deadline}
		c.mu.Unlock()
		channel <- observation
	}
}

func (c *configDeadlineConn) SetReadDeadline(deadline time.Time) error {
	c.record(deadline, c.reads)
	return c.Conn.SetReadDeadline(deadline)
}

func (c *configDeadlineConn) SetWriteDeadline(deadline time.Time) error {
	c.record(deadline, c.writes)
	return c.Conn.SetWriteDeadline(deadline)
}

func configWrite(conn net.Conn, bytes []byte) error {
	for len(bytes) != 0 {
		n, err := conn.Write(bytes)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrNoProgress
		}
		bytes = bytes[n:]
	}
	return nil
}

func configFrame(command byte, sequence uint32, body []byte) []byte {
	bytes := make([]byte, 10+len(body))
	binary.BigEndian.PutUint32(bytes[:4], uint32(len(bytes)))
	bytes[4] = command
	binary.BigEndian.PutUint32(bytes[6:10], sequence)
	copy(bytes[10:], body)
	return bytes
}

func configRead(conn net.Conn) ([]byte, error) {
	var header [10]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(header[:4])
	if length < 10 || length > 1<<20 {
		return nil, fmt.Errorf("invalid raw frame length %d", length)
	}
	frame := make([]byte, length)
	copy(frame, header[:])
	_, err := io.ReadFull(conn, frame[10:])
	return frame, err
}

func configOpenDeadlinePeer(t *testing.T, role string, assembly, writing time.Duration, reads, writes chan configDeadline) net.Conn {
	t.Helper()
	inputAssembly, inputWriting := assembly, writing
	session := neta.SessionConfig{FrameAssemblyTimeout: &inputAssembly, WriteTimeout: &inputWriting, EnquireIdle: durationPointer(0)}
	wrap := func(conn net.Conn) net.Conn { return &configDeadlineConn{Conn: conn, reads: reads, writes: writes} }
	listener := configListen(t)
	if role == "server" {
		listener.wrap = wrap
		server, err := neta.NewServer(neta.ServerConfig{Listener: listener, Session: session, Handlers: neta.Handlers{OnRequest: configEcho}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { configStop(t, server.Stop, server.WaitCallbacks) })
		inputAssembly, inputWriting = 0, 0
		if err := server.Start(); err != nil {
			t.Fatal(err)
		}
		peer, err := net.DialTimeout("tcp", server.Addr().String(), 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = peer.Close() })
		_ = peer.SetDeadline(time.Now().Add(5 * time.Second))
		if err := configWrite(peer, configFrame(0x01, 41, append([]byte{1}, []byte("raw-peer")...))); err != nil {
			t.Fatal(err)
		}
		response, err := configRead(peer)
		if err != nil || len(response) < 10 || response[4] != 0x81 || response[5] != 0 || binary.BigEndian.Uint32(response[6:10]) != 41 {
			t.Fatalf("server Bind response=%x error=%v", response, err)
		}
		return peer
	}
	accepted := make(chan net.Conn, 1)
	result := make(chan error, 1)
	go func() {
		peer, err := listener.Accept()
		if err == nil {
			_ = peer.SetDeadline(time.Now().Add(5 * time.Second))
			request, readErr := configRead(peer)
			err = readErr
			if err == nil {
				if request[4] != 0x01 {
					err = fmt.Errorf("expected Bind, got %x", request)
				} else {
					err = configWrite(peer, configFrame(0x81, binary.BigEndian.Uint32(request[6:10]), append([]byte{1}, []byte("raw-server")...)))
				}
			}
		}
		accepted <- peer
		result <- err
	}()
	client, err := neta.NewClient(neta.ClientConfig{
		Address: listener.Addr().String(), SystemID: "client", Session: session,
		Handlers: neta.Handlers{OnRequest: configEcho},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
			if conn != nil {
				conn = wrap(conn)
			}
			return conn, err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { configStop(t, client.Stop, client.WaitCallbacks) })
	inputAssembly, inputWriting = 0, 0
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	peer := configReceive(t, accepted)
	if peer != nil {
		t.Cleanup(func() { _ = peer.Close() })
	}
	if err := configReceive(t, result); err != nil {
		t.Fatal(err)
	}
	return peer
}

func TestPhase2PublicSessionDeadlinesIndependentSwappedAndCopied(t *testing.T) {
	for _, swapped := range []bool{false, true} {
		t.Run(fmt.Sprintf("swapped=%v", swapped), func(t *testing.T) {
			assembly := [2]time.Duration{2 * time.Second, 5 * time.Second}
			writing := [2]time.Duration{3 * time.Second, 7 * time.Second}
			if swapped {
				assembly[0], assembly[1] = assembly[1], assembly[0]
				writing[0], writing[1] = writing[1], writing[0]
			}
			var peers [2]net.Conn
			var reads, writes [2]chan configDeadline
			for i, role := range []string{"client", "server"} {
				reads[i], writes[i] = make(chan configDeadline, 4), make(chan configDeadline, 4)
				peers[i] = configOpenDeadlinePeer(t, role, assembly[i], writing[i], reads[i], writes[i])
			}
			for i, peer := range peers {
				request := configFrame(0x04, 77, nil)
				if err := configWrite(peer, request[:1]); err != nil {
					t.Fatal(err)
				}
				read := configReceive(t, reads[i])
				if read.deadline.Before(read.readFinished.Add(assembly[i])) || read.deadline.After(read.observed.Add(assembly[i])) {
					t.Fatalf("role %d assembly=%s observation=%+v", i, assembly[i], read)
				}
				if err := configWrite(peer, request[1:]); err != nil {
					t.Fatal(err)
				}
				write := configReceive(t, writes[i])
				if write.deadline.Before(write.readFinished.Add(writing[i])) || write.deadline.After(write.observed.Add(writing[i])) {
					t.Fatalf("role %d write=%s observation=%+v", i, writing[i], write)
				}
				response, err := configRead(peer)
				if err != nil || len(response) != 10 || response[4] != 0x84 || response[5] != 0 || binary.BigEndian.Uint32(response[6:10]) != 77 {
					t.Fatalf("control response=%x error=%v", response, err)
				}
			}
		})
	}
}
