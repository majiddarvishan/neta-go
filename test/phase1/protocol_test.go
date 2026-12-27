package phase1_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	neta "github.com/majiddarvishan/neta-go"
)

type packet struct {
	command byte
	status  byte
	seq     uint32
	body    []byte
}

func packetBytes(p packet) []byte {
	b := make([]byte, 10+len(p.body))
	binary.BigEndian.PutUint32(b[:4], uint32(len(b)))
	b[4], b[5] = p.command, p.status
	binary.BigEndian.PutUint32(b[6:10], p.seq)
	copy(b[10:], p.body)
	return b
}

func writePacket(t *testing.T, conn net.Conn, p packet) {
	t.Helper()
	b := packetBytes(p)
	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for len(b) > 0 {
		n, err := conn.Write(b)
		if err != nil {
			t.Fatal(err)
		}
		b = b[n:]
	}
	if len(p.body) <= 32 {
		t.Logf("raw TX %x", packetBytes(p))
	} else {
		t.Logf("raw TX command=%02x status=%02x sequence=%d length=%d", p.command, p.status, p.seq, 10+len(p.body))
	}
}

func readPacket(t *testing.T, conn net.Conn) packet {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 10)
	if _, err := io.ReadFull(conn, b); err != nil {
		t.Fatal(err)
	}
	length := binary.BigEndian.Uint32(b[:4])
	if length < 10 || length > 1<<20 {
		t.Fatalf("invalid raw frame length=%d", length)
	}
	p := packet{command: b[4], status: b[5], seq: binary.BigEndian.Uint32(b[6:10]), body: make([]byte, length-10)}
	if _, err := io.ReadFull(conn, p.body); err != nil {
		t.Fatal(err)
	}
	if len(p.body) <= 32 {
		t.Logf("raw RX %x", packetBytes(p))
	} else {
		t.Logf("raw RX command=%02x status=%02x sequence=%d length=%d", p.command, p.status, p.seq, length)
	}
	return p
}

func wantPacket(t *testing.T, got, want packet) {
	t.Helper()
	if got.command != want.command || got.status != want.status || got.seq != want.seq || !bytes.Equal(got.body, want.body) {
		t.Fatalf("packet command/status/seq=%02x/%02x/%d body length=%d; want=%02x/%02x/%d length=%d", got.command, got.status, got.seq, len(got.body), want.command, want.status, want.seq, len(want.body))
	}
}

func bindBody(version int, direction byte, id string) []byte {
	body := append([]byte{direction}, []byte(id)...)
	if version == 1 {
		body = append(body, 0)
	}
	return body
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for observable event")
		var zero T
		return zero
	}
}

type result struct {
	response neta.Response
	err      error
}

type endpoint struct {
	conn     net.Conn
	requests chan neta.IncomingRequest
	send     func([]byte, neta.Completion) error
	reply    func(neta.IncomingRequest, []byte, neta.Status) error
	started  chan struct{}
	release  func()
}

func openEndpoint(t *testing.T, role string, version int, direction byte, id string, busy, block bool) *endpoint {
	t.Helper()
	e := &endpoint{requests: make(chan neta.IncomingRequest, 8), started: make(chan struct{})}
	released := make(chan struct{})
	e.release = sync.OnceFunc(func() { close(released) })
	bound := make(chan struct{}, 1)
	handlers := neta.Handlers{
		OnBound: func(neta.Connection) {
			bound <- struct{}{}
			if block {
				close(e.started)
				<-released
			}
		},
		OnRequest: func(req neta.IncomingRequest) { e.requests <- req },
	}
	idle, timeout := time.Duration(0), 5*time.Second
	session := neta.SessionConfig{EnquireIdle: &idle, RequestTimeout: &timeout, ApplicationConcurrency: 1}
	if block {
		session.InboundQueueFrames = 1
	}
	e.reply = func(req neta.IncomingRequest, payload []byte, status neta.Status) error {
		return req.Reply(payload, status)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if role == "server" {
		server, err := neta.NewServer(neta.ServerConfig{
			ListenAddress: "127.0.0.1:0", Versions: []neta.ProtocolVersion{neta.ProtocolVersion(version)},
			Session: session, Handlers: handlers, BusyPeers: map[string]bool{id: busy},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := server.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			e.release()
			stopCtx, stopCancel := context.WithTimeout(context.Background(), time.Second)
			defer stopCancel()
			_ = server.Stop(stopCtx)
			if err := server.WaitCallbacks(stopCtx); err != nil {
				t.Errorf("Server.WaitCallbacks: %v", err)
			}
		})
		conn, err := net.DialTimeout("tcp", server.Addr().String(), 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		e.conn = conn
		t.Cleanup(func() { _ = conn.Close() })
		writePacket(t, conn, packet{command: 1, seq: 0xffffffff, body: bindBody(version, direction, id)})
		response := readPacket(t, conn)
		if response.command != 0x81 || response.status != 0 || response.seq != 0xffffffff || len(response.body) < 1 || response.body[0] != direction {
			t.Fatalf("invalid Bind response: %+v", response)
		}
		if version == 1 && response.body[len(response.body)-1] != 0 || version == 2 && bytes.IndexByte(response.body[1:], 0) >= 0 {
			t.Fatalf("invalid V%d Bind response body=%x", version, response.body)
		}
		e.send = func(payload []byte, callback neta.Completion) error {
			return server.RequestAsync(context.Background(), id, payload, callback)
		}
	} else {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		bindType := neta.BindBiDirectional
		if direction == 0 {
			bindType = neta.BindUniDirectional
			handlers.OnRequest = nil
		}
		client, err := neta.NewClient(neta.ClientConfig{
			Address: listener.Addr().String(), SystemID: id, Version: neta.ProtocolVersion(version),
			BindType: bindType, BusyAgreed: busy, Reconnect: neta.ReconnectConfig{Enabled: false},
			Session: session, Handlers: handlers,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			e.release()
			stopCtx, stopCancel := context.WithTimeout(context.Background(), time.Second)
			defer stopCancel()
			_ = client.Stop(stopCtx)
			if err := client.WaitCallbacks(stopCtx); err != nil {
				t.Errorf("Client.WaitCallbacks: %v", err)
			}
		})
		connecting := make(chan error, 1)
		go func() { connecting <- client.Connect(ctx) }()
		if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		conn, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		e.conn = conn
		t.Cleanup(func() { _ = conn.Close() })
		request := readPacket(t, conn)
		if request.seq == 0 {
			t.Fatal("Client allocated sequence zero")
		}
		wantPacket(t, request, packet{command: 1, seq: request.seq, body: bindBody(version, direction, id)})
		writePacket(t, conn, packet{command: 0x81, seq: request.seq, body: bindBody(version, direction, "peer")})
		if err := receive(t, connecting); err != nil {
			t.Fatal(err)
		}
		if _, ok := client.Connection(); !ok {
			t.Fatal("Client has no bound connection")
		}
		e.send = func(payload []byte, callback neta.Completion) error {
			return client.RequestAsync(context.Background(), payload, callback)
		}
	}
	receive(t, bound)
	t.Logf("config role=%s V%d direction=%d id_bytes=%d reconnect=false idle_probe=0 request_timeout=5s application_concurrency=1 overload=%v blocked_queue_limit=%v; other limits=Go-first defaults; network=TCP/loopback", role, version, direction, len(id), busy, block)
	return e
}

func TestPhase1LiveIndependentPeer(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, version := range []int{1, 2} {
			sizes := []int{19}
			if version == 2 {
				sizes = append(sizes, 20)
			}
			for _, size := range sizes {
				t.Run(fmt.Sprintf("%s/V%d/id%d", role, version, size), func(t *testing.T) {
					e := openEndpoint(t, role, version, 1, strings.Repeat("x", size), false, false)
					for i, payload := range [][]byte{nil, {0, 1, 0xfe, 0xff}, bytes.Repeat([]byte{0xa5}, (1<<20)-10)} {
						seq := uint32(0xffffffff - i)
						writePacket(t, e.conn, packet{command: 2, seq: seq, body: payload})
						req := receive(t, e.requests)
						if req.Sequence != seq || !bytes.Equal(req.Payload, payload) {
							t.Fatal("request identity or raw payload changed")
						}
						if err := e.reply(req, req.Payload, 0); err != nil {
							t.Fatal(err)
						}
						wantPacket(t, readPacket(t, e.conn), packet{command: 0x82, seq: seq, body: payload})
					}
					completed := make(chan result, 2)
					if err := e.send([]byte{0, 0xff, 0x42}, func(r neta.Response, err error) { completed <- result{r, err} }); err != nil {
						t.Fatal(err)
					}
					request := readPacket(t, e.conn)
					seq := request.seq
					if seq == 0 {
						t.Fatal("send allocated sequence zero")
					}
					wantPacket(t, request, packet{command: 2, seq: seq, body: []byte{0, 0xff, 0x42}})
					writePacket(t, e.conn, packet{command: 0x82, seq: seq + 100, body: []byte("unmatched")})
					writePacket(t, e.conn, packet{command: 0x82, seq: seq, body: []byte("matched")})
					got := receive(t, completed)
					if got.err != nil || got.response.Sequence != seq || got.response.Status != 0 || string(got.response.Payload) != "matched" {
						t.Fatalf("correlation result=%+v", got)
					}
					writePacket(t, e.conn, packet{command: 4, seq: 0xffffffff})
					wantPacket(t, readPacket(t, e.conn), packet{command: 0x84, seq: 0xffffffff})
					select {
					case extra := <-completed:
						t.Fatalf("duplicate completion: %+v", extra)
					default:
					}
					writePacket(t, e.conn, packet{command: 3, seq: 0xfffffffe})
					wantPacket(t, readPacket(t, e.conn), packet{command: 0x83, seq: 0xfffffffe})
				})
			}
		}
	}
}

func TestPhase1LiveBusyAndUnsupportedPeer(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, version := range []int{1, 2} {
			for _, busy := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/V%d/busy%v", role, version, busy), func(t *testing.T) {
					e := openEndpoint(t, role, version, 1, "bounded-peer", busy, true)
					receive(t, e.started)
					writePacket(t, e.conn, packet{command: 2, seq: 900, body: []byte("queued")})
					writePacket(t, e.conn, packet{command: 4, seq: 901})
					wantPacket(t, readPacket(t, e.conn), packet{command: 0x84, seq: 901})
					select {
					case req := <-e.requests:
						t.Fatalf("OnRequest ran before OnBound returned: %d", req.Sequence)
					default:
					}
					writePacket(t, e.conn, packet{command: 2, seq: 902, body: []byte("refused")})
					if !busy {
						expectClosed(t, e.conn)
						return
					}
					wantPacket(t, readPacket(t, e.conn), packet{command: 0x82, status: 0xfe, seq: 902})
					writePacket(t, e.conn, packet{command: 4, seq: 903})
					wantPacket(t, readPacket(t, e.conn), packet{command: 0x84, seq: 903})
					e.release()
					for _, seq := range []uint32{900, 901} {
						if seq == 901 {
							writePacket(t, e.conn, packet{command: 2, seq: seq, body: []byte("released")})
						}
						req := receive(t, e.requests)
						if req.Sequence != seq {
							t.Fatalf("unexpected dispatch sequence=%d want=%d", req.Sequence, seq)
						}
						if err := e.reply(req, req.Payload, 0); err != nil {
							t.Fatal(err)
						}
						wantPacket(t, readPacket(t, e.conn), packet{command: 0x82, seq: seq, body: req.Payload})
					}
					writePacket(t, e.conn, packet{command: 2, seq: 904, body: []byte("recovered")})
					req := receive(t, e.requests)
					if req.Sequence != 904 {
						t.Fatalf("refused request dispatched later: %d", req.Sequence)
					}
					if err := e.reply(req, nil, 0xfe); !errors.Is(err, neta.ErrProtocol) {
						t.Fatalf("application Busy error=%v", err)
					}
					if err := e.reply(req, req.Payload, 0); err != nil {
						t.Fatal(err)
					}
					wantPacket(t, readPacket(t, e.conn), packet{command: 0x82, seq: 904, body: req.Payload})
				})
			}
		}
	}
}

func expectClosed(t *testing.T, conn net.Conn) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var one [1]byte
	n, err := conn.Read(one[:])
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("peer did not close the invalid connection")
	}
	if n != 0 || err == nil {
		t.Fatalf("expected close without response, received=%x error=%v", one[:n], err)
	}
}

func TestPhase1LiveRejectMalformedFrames(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, version := range []int{1, 2} {
			for _, tc := range []struct {
				name string
				p    packet
			}{
				{"zero-sequence", packet{command: 4}},
				{"control-body", packet{command: 4, seq: 1, body: []byte{0}}},
				{"busy-request", packet{command: 2, status: 0xfe, seq: 1}},
				{"busy-control", packet{command: 0x84, status: 0xfe, seq: 1}},
				{"busy-body", packet{command: 0x82, status: 0xfe, seq: 1, body: []byte{0}}},
				{"unknown-command", packet{command: 0x7f, seq: 1}},
			} {
				t.Run(fmt.Sprintf("%s/V%d/%s", role, version, tc.name), func(t *testing.T) {
					e := openEndpoint(t, role, version, 1, "invalid-peer", false, false)
					writePacket(t, e.conn, tc.p)
					expectClosed(t, e.conn)
				})
			}
		}
	}
}

func TestPhase1LiveBusyCompletion(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, version := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/V%d", role, version), func(t *testing.T) {
				e := openEndpoint(t, role, version, 1, "busy-aware-peer", true, false)
				completed := make(chan result, 1)
				if err := e.send(nil, func(r neta.Response, err error) { completed <- result{r, err} }); err != nil {
					t.Fatal(err)
				}
				request := readPacket(t, e.conn)
				seq := request.seq
				if seq == 0 {
					t.Fatal("send allocated sequence zero")
				}
				wantPacket(t, request, packet{command: 2, seq: seq})
				writePacket(t, e.conn, packet{command: 0x82, status: 0xfe, seq: seq})
				got := receive(t, completed)
				if got.err != nil || got.response.Sequence != seq || got.response.Status != 0xfe || len(got.response.Payload) != 0 {
					t.Fatalf("Busy completion=%+v", got)
				}
				writePacket(t, e.conn, packet{command: 4, seq: 100})
				wantPacket(t, readPacket(t, e.conn), packet{command: 0x84, seq: 100})
			})
		}
	}
}

func TestPhase1LiveRejectLengths(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, version := range []int{1, 2} {
			for _, length := range []uint32{9, (1 << 20) + 1, 0xffffffff} {
				t.Run(fmt.Sprintf("%s/V%d/length%d", role, version, length), func(t *testing.T) {
					e := openEndpoint(t, role, version, 1, "length-peer", false, false)
					header := packetBytes(packet{command: 2, seq: 1})
					binary.BigEndian.PutUint32(header[:4], length)
					if _, err := e.conn.Write(header); err != nil {
						t.Fatal(err)
					}
					expectClosed(t, e.conn)
				})
			}
		}
	}
}

func TestPhase1LiveRejectBind(t *testing.T) {
	for _, version := range []int{1, 2} {
		for _, tc := range []struct {
			name string
			body []byte
		}{
			{"too-long", bindBody(version, 1, strings.Repeat("x", 21))},
			{"embedded-nul", bindBody(version, 1, "a\x00b")},
			{"invalid-direction", bindBody(version, 2, "peer")},
		} {
			t.Run(fmt.Sprintf("server/V%d/%s", version, tc.name), func(t *testing.T) {
				server, err := neta.NewServer(neta.ServerConfig{ListenAddress: "127.0.0.1:0", Versions: []neta.ProtocolVersion{neta.ProtocolVersion(version)}, Handlers: neta.Handlers{OnRequest: func(neta.IncomingRequest) {}}})
				if err != nil {
					t.Fatal(err)
				}
				if err := server.Start(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					ctx, cancel := context.WithTimeout(context.Background(), time.Second)
					defer cancel()
					_ = server.Stop(ctx)
				})
				conn, err := net.DialTimeout("tcp", server.Addr().String(), 5*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				writePacket(t, conn, packet{command: 1, seq: 1, body: tc.body})
				expectClosed(t, conn)
			})
			t.Run(fmt.Sprintf("client/V%d/%s", version, tc.name), func(t *testing.T) {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
				client, err := neta.NewClient(neta.ClientConfig{Address: listener.Addr().String(), SystemID: "local", Version: neta.ProtocolVersion(version), Reconnect: neta.ReconnectConfig{Enabled: false}, Handlers: neta.Handlers{OnRequest: func(neta.IncomingRequest) {}}})
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				t.Cleanup(func() { _ = client.Stop(ctx) })
				connected := make(chan error, 1)
				go func() { connected <- client.Connect(ctx) }()
				if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
					t.Fatal(err)
				}
				conn, err := listener.Accept()
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				request := readPacket(t, conn)
				writePacket(t, conn, packet{command: 0x81, seq: request.seq, body: tc.body})
				if err := receive(t, connected); err == nil {
					t.Fatal("malformed Bind Response accepted")
				}
			})
		}
	}
}

func TestPhase1Unidirectional(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprintf("V%d/server", version), func(t *testing.T) {
			e := openEndpoint(t, "server", version, 0, "uni-peer", false, false)
			if err := e.send(nil, func(neta.Response, error) {}); !errors.Is(err, neta.ErrProtocol) {
				t.Fatalf("uni-directional server request error=%v", err)
			}
			writePacket(t, e.conn, packet{command: 2, seq: 100, body: []byte("client-to-server")})
			req := receive(t, e.requests)
			if err := e.reply(req, req.Payload, 0); err != nil {
				t.Fatal(err)
			}
			wantPacket(t, readPacket(t, e.conn), packet{command: 0x82, seq: 100, body: []byte("client-to-server")})
		})
		t.Run(fmt.Sprintf("V%d/client", version), func(t *testing.T) {
			e := openEndpoint(t, "client", version, 0, "uni-client", false, false)
			writePacket(t, e.conn, packet{command: 2, seq: 100, body: []byte("ignored-peer-request")})
			writePacket(t, e.conn, packet{command: 4, seq: 101})
			wantPacket(t, readPacket(t, e.conn), packet{command: 0x84, seq: 101})
			completed := make(chan result, 1)
			if err := e.send([]byte("allowed"), func(r neta.Response, err error) { completed <- result{r, err} }); err != nil {
				t.Fatal(err)
			}
			request := readPacket(t, e.conn)
			seq := request.seq
			if seq == 0 {
				t.Fatal("send allocated sequence zero")
			}
			wantPacket(t, request, packet{command: 2, seq: seq, body: []byte("allowed")})
			writePacket(t, e.conn, packet{command: 0x82, seq: seq})
			if got := receive(t, completed); got.err != nil || got.response.Sequence != seq {
				t.Fatalf("uni-directional completion=%+v", got)
			}
		})
	}
}
