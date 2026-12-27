package phase2_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	neta "github.com/majiddarvishan/neta-go"
)

const messageFrameBytes = 1 << 20

type messageResult struct {
	response neta.Response
	err      error
}

type messageEndpoint struct {
	role        string
	version     neta.ProtocolVersion
	client      *neta.Client
	server      *neta.Server
	listener    net.Listener
	bound       chan neta.Connection
	connections []neta.Connection
}

func messageNoResources(t *testing.T, label string, stats neta.Stats) {
	t.Helper()
	if stats.ActiveSessions != 0 || stats.PendingBinds != 0 || stats.InboundQueueFrames != 0 || stats.OutboundQueueFrames != 0 || stats.Pending != 0 || stats.AsyncSlots != 0 || stats.InboundQueueBytes != 0 || stats.OutboundQueueBytes != 0 || stats.ResponseBytes != 0 || stats.ApplicationBytes != 0 {
		t.Errorf("%s retained resources: %+v", label, stats)
	}
}

func messageWaitStats(t *testing.T, stats func() neta.Stats, condition func(neta.Stats) bool) neta.Stats {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		current := stats()
		if condition(current) {
			return current
		}
		select {
		case <-ticker.C:
		case <-timer.C:
			t.Fatalf("public stats condition not reached: %+v", current)
		}
	}
}

func messageResourcesEmpty(stats neta.Stats) bool {
	return stats.InboundQueueFrames == 0 && stats.OutboundQueueFrames == 0 && stats.Pending == 0 && stats.AsyncSlots == 0 && stats.InboundQueueBytes == 0 && stats.OutboundQueueBytes == 0 && stats.ResponseBytes == 0 && stats.ApplicationBytes == 0
}

func messageRead(t *testing.T, peer net.Conn) []byte {
	t.Helper()
	if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	frame, err := configRead(peer)
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func messageWrite(t *testing.T, peer net.Conn, command byte, sequence uint32, body []byte) {
	t.Helper()
	if err := peer.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := configWrite(peer, configFrame(command, sequence, body)); err != nil {
		t.Fatal(err)
	}
}

func messageWantFrame(t *testing.T, frame []byte, command, status byte, sequence uint32, payload []byte) {
	t.Helper()
	if len(frame) != 10+len(payload) || binary.BigEndian.Uint32(frame[:4]) != uint32(len(frame)) || frame[4] != command || frame[5] != status || binary.BigEndian.Uint32(frame[6:10]) != sequence || !bytes.Equal(frame[10:], payload) {
		t.Fatalf("raw frame command/status/seq/length=%02x/%02x/%d/%d; want=%02x/%02x/%d/%d", frame[4], frame[5], binary.BigEndian.Uint32(frame[6:10]), len(frame), command, status, sequence, 10+len(payload))
	}
}

func newMessageEndpoint(t *testing.T, role string, version neta.ProtocolVersion, session neta.SessionConfig, owner neta.OwnerLimits, handlers neta.Handlers) *messageEndpoint {
	t.Helper()
	endpoint := &messageEndpoint{role: role, version: version, bound: make(chan neta.Connection, 16)}
	originalBound := handlers.OnBound
	handlers.OnBound = func(conn neta.Connection) {
		endpoint.bound <- conn
		if originalBound != nil {
			originalBound(conn)
		}
	}
	if handlers.OnRequest == nil {
		handlers.OnRequest = configEcho
	}
	if session.EnquireIdle == nil {
		session.EnquireIdle = durationPointer(0)
	}
	if role == "server" {
		server, err := neta.NewServer(neta.ServerConfig{
			ListenAddress: "127.0.0.1:0", Versions: []neta.ProtocolVersion{version},
			Session: session, OwnerLimits: owner, Workers: neta.WorkerConfig{Application: 4, Completion: 2, Lifecycle: 2}, Handlers: handlers,
		})
		if err != nil {
			t.Fatal(err)
		}
		endpoint.server = server
		t.Cleanup(func() {
			configStop(t, server.Stop, server.WaitCallbacks)
			messageNoResources(t, "server owner", server.Stats())
			for _, conn := range endpoint.connections {
				messageNoResources(t, "server generation", conn.Stats())
			}
		})
		if err := server.Start(); err != nil {
			t.Fatal(err)
		}
	} else {
		listener := configListen(t)
		endpoint.listener = listener
		client, err := neta.NewClient(neta.ClientConfig{
			Address: listener.Addr().String(), SystemID: "local-client", Version: version,
			Session: session, OwnerLimits: owner, Workers: neta.WorkerConfig{Application: 4, Completion: 2, Lifecycle: 2}, Handlers: handlers,
		})
		if err != nil {
			t.Fatal(err)
		}
		endpoint.client = client
		t.Cleanup(func() {
			configStop(t, client.Stop, client.WaitCallbacks)
			messageNoResources(t, "client owner", client.Stats())
			for _, conn := range endpoint.connections {
				messageNoResources(t, "client generation", conn.Stats())
			}
		})
	}
	return endpoint
}

func (e *messageEndpoint) stats() neta.Stats {
	if e.client != nil {
		return e.client.Stats()
	}
	return e.server.Stats()
}

func (e *messageEndpoint) connectRaw(t *testing.T) (net.Conn, neta.Connection) {
	t.Helper()
	bindBody := append([]byte{1}, []byte("raw-peer")...)
	if e.version == neta.ProtocolV1 {
		bindBody = append(bindBody, 0)
	}
	var peer net.Conn
	if e.server != nil {
		var err error
		peer, err = net.DialTimeout("tcp", e.server.Addr().String(), 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = peer.Close() })
		messageWrite(t, peer, 0x01, 71, bindBody)
		response := messageRead(t, peer)
		if response[4] != 0x81 || response[5] != 0 || binary.BigEndian.Uint32(response[6:10]) != 71 {
			t.Fatalf("server Bind failed: %x", response)
		}
	} else {
		accepted := make(chan net.Conn, 1)
		result := make(chan error, 1)
		go func() {
			socket, err := e.listener.Accept()
			if err == nil {
				_ = socket.SetDeadline(time.Now().Add(5 * time.Second))
				request, readErr := configRead(socket)
				err = readErr
				if err == nil {
					if request[4] != 0x01 || request[5] != 0 || binary.BigEndian.Uint32(request[6:10]) == 0 {
						err = fmt.Errorf("invalid client Bind: %x", request)
					} else {
						err = configWrite(socket, configFrame(0x81, binary.BigEndian.Uint32(request[6:10]), bindBody))
					}
				}
			}
			accepted <- socket
			result <- err
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := e.client.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		peer = configReceive(t, accepted)
		if peer != nil {
			t.Cleanup(func() { _ = peer.Close() })
		}
		if err := configReceive(t, result); err != nil {
			t.Fatal(err)
		}
	}
	conn := configReceive(t, e.bound)
	if conn.Info().State != "bound" || conn.Info().ID == 0 {
		t.Fatal("OnBound did not publish an active generation")
	}
	e.connections = append(e.connections, conn)
	return peer, conn
}

func (e *messageEndpoint) request(ctx context.Context, payload []byte) (neta.Response, error) {
	if e.client != nil {
		return e.client.Request(ctx, payload)
	}
	return e.server.Request(ctx, "raw-peer", payload)
}

func (e *messageEndpoint) requestAsync(ctx context.Context, payload []byte, done neta.Completion) error {
	if e.client != nil {
		return e.client.RequestAsync(ctx, payload, done)
	}
	return e.server.RequestAsync(ctx, "raw-peer", payload, done)
}

func (e *messageEndpoint) oneWay(payload []byte) error {
	if e.client != nil {
		return e.client.SendOneWay(payload)
	}
	return e.server.SendOneWay("raw-peer", payload)
}

func (e *messageEndpoint) respond(token neta.ResponseToken, payload []byte) error {
	if e.client != nil {
		return e.client.SendResponse(token, payload, neta.StatusOK)
	}
	return e.server.SendResponse(token, payload, neta.StatusOK)
}

func TestPhase2PublicMaximumFrameAcceptedBothRolesVersions(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, version := range []neta.ProtocolVersion{neta.ProtocolV1, neta.ProtocolV2} {
			t.Run(fmt.Sprintf("%s/V%d", role, version), func(t *testing.T) {
				release, entered := make(chan struct{}), make(chan struct{})
				unblock := sync.OnceFunc(func() { close(release) })
				defer unblock()
				var requests atomic.Int32
				endpoint := newMessageEndpoint(t, role, version,
					neta.SessionConfig{InboundQueueBytes: messageFrameBytes}, neta.OwnerLimits{InboundQueueBytes: messageFrameBytes},
					neta.Handlers{
						OnBound: func(neta.Connection) { close(entered); <-release },
						OnRequest: func(req neta.IncomingRequest) {
							requests.Add(1)
							if err := req.Reply(req.Payload, neta.StatusOK); err != nil {
								t.Errorf("maximum-frame Reply: %v", err)
							}
						},
					})
				peer, conn := endpoint.connectRaw(t)
				configReceive(t, entered)
				payload := bytes.Repeat([]byte{0xa5}, messageFrameBytes-10)
				messageWrite(t, peer, 0x02, 111, payload)
				queued := messageWaitStats(t, endpoint.stats, func(stats neta.Stats) bool {
					return stats.InboundQueueFrames == 1 && stats.InboundQueueBytes == messageFrameBytes
				})
				local := conn.Stats()
				if requests.Load() != 0 || local.InboundQueueFrames != 1 || local.InboundQueueBytes != messageFrameBytes || queued.SessionQueueBytesFull != 0 || queued.OwnerQueueBytesFull != 0 {
					t.Fatalf("frame boundary was not accepted intact: requests=%d owner=%+v session=%+v", requests.Load(), queued, local)
				}
				messageWrite(t, peer, 0x04, 112, nil)
				messageWantFrame(t, messageRead(t, peer), 0x84, 0, 112, nil)
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				completed := make(chan messageResult, 1)
				go func() {
					response, err := endpoint.request(ctx, []byte("response-independent-of-bound"))
					completed <- messageResult{response, err}
				}()
				outbound := messageRead(t, peer)
				if outbound[4] != 0x02 || binary.BigEndian.Uint32(outbound[6:10]) == 0 {
					t.Fatalf("outbound Request did not reach raw peer: %x", outbound)
				}
				messageWrite(t, peer, 0x82, binary.BigEndian.Uint32(outbound[6:10]), outbound[10:])
				result := configReceive(t, completed)
				if result.err != nil || result.response.ConnectionID != conn.Info().ID || !bytes.Equal(result.response.Payload, outbound[10:]) || requests.Load() != 0 {
					t.Fatalf("response did not bypass OnBound gate: response=%+v error=%v requests=%d", result.response, result.err, requests.Load())
				}
				unblock()
				messageWantFrame(t, messageRead(t, peer), 0x82, 0, 111, payload)
				messageWaitStats(t, endpoint.stats, messageResourcesEmpty)
				if requests.Load() != 1 {
					t.Fatalf("maximum frame dispatched %d times", requests.Load())
				}
			})
		}
	}
}

func TestPhase2PublicSyncAsyncAndOneWayRealCorrelation(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, version := range []neta.ProtocolVersion{neta.ProtocolV1, neta.ProtocolV2} {
			t.Run(fmt.Sprintf("%s/V%d", role, version), func(t *testing.T) {
				endpoint := newMessageEndpoint(t, role, version, neta.SessionConfig{}, neta.OwnerLimits{}, neta.Handlers{})
				peer, conn := endpoint.connectRaw(t)
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				for _, async := range []bool{false, true} {
					payload := []byte(fmt.Sprintf("async=%v", async))
					completed := make(chan messageResult, 2)
					var callbacks atomic.Int32
					if async {
						if err := endpoint.requestAsync(ctx, payload, func(response neta.Response, err error) {
							callbacks.Add(1)
							completed <- messageResult{response, err}
						}); err != nil {
							t.Fatal(err)
						}
					} else {
						go func() {
							response, err := endpoint.request(ctx, payload)
							completed <- messageResult{response, err}
						}()
					}
					request := messageRead(t, peer)
					sequence := binary.BigEndian.Uint32(request[6:10])
					messageWantFrame(t, request, 0x02, 0, sequence, payload)
					if sequence == 0 {
						t.Fatal("zero outgoing Sequence")
					}
					messageWrite(t, peer, 0x82, sequence, payload)
					result := configReceive(t, completed)
					if result.err != nil || result.response.ConnectionID != conn.Info().ID || result.response.Sequence != sequence || result.response.Status != neta.StatusOK || !bytes.Equal(result.response.Payload, payload) {
						t.Fatalf("correlation result=%+v error=%v", result.response, result.err)
					}
					messageWaitStats(t, endpoint.stats, messageResourcesEmpty)
					if async && callbacks.Load() != 1 {
						t.Fatalf("Async produced %d callbacks", callbacks.Load())
					}
				}
				if err := endpoint.oneWay([]byte("one-way")); err != nil {
					t.Fatal(err)
				}
				request := messageRead(t, peer)
				sequence := binary.BigEndian.Uint32(request[6:10])
				messageWantFrame(t, request, 0x02, 0, sequence, []byte("one-way"))
				before := endpoint.stats()
				messageWrite(t, peer, 0x82, sequence, []byte("untracked"))
				messageWaitStats(t, endpoint.stats, func(stats neta.Stats) bool {
					return stats.LateResponses == before.LateResponses+1 && messageResourcesEmpty(stats)
				})
			})
		}
	}
}

func messageClient(t *testing.T, address, id string, busy bool) *neta.Client {
	t.Helper()
	client, err := neta.NewClient(neta.ClientConfig{
		Address: address, SystemID: id, BindType: neta.BindUniDirectional, BusyAgreed: busy,
		Session: neta.SessionConfig{EnquireIdle: durationPointer(0), RequestTimeout: durationPointer(5 * time.Second)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var conn neta.Connection
	t.Cleanup(func() {
		configStop(t, client.Stop, client.WaitCallbacks)
		messageNoResources(t, "sending client owner", client.Stats())
		messageNoResources(t, "sending client generation", conn.Stats())
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	var ok bool
	conn, ok = client.Connection()
	if !ok {
		t.Fatal("connected client has no active generation")
	}
	return client
}

func messageNewServer(t *testing.T, handlers neta.Handlers, busyPeers map[string]bool) *neta.Server {
	t.Helper()
	var handlesMu sync.Mutex
	var handles []neta.Connection
	onBound := handlers.OnBound
	handlers.OnBound = func(conn neta.Connection) {
		handlesMu.Lock()
		handles = append(handles, conn)
		handlesMu.Unlock()
		if onBound != nil {
			onBound(conn)
		}
	}
	server, err := neta.NewServer(neta.ServerConfig{
		ListenAddress: "127.0.0.1:0", Session: neta.SessionConfig{InboundQueueBytes: messageFrameBytes, EnquireIdle: durationPointer(0)},
		OwnerLimits: neta.OwnerLimits{InboundQueueBytes: messageFrameBytes}, Workers: neta.WorkerConfig{Application: 4, Completion: 2, Lifecycle: 2},
		Handlers: handlers, BusyPeers: busyPeers,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		configStop(t, server.Stop, server.WaitCallbacks)
		messageNoResources(t, "receiving server owner", server.Stats())
		handlesMu.Lock()
		defer handlesMu.Unlock()
		for _, conn := range handles {
			messageNoResources(t, "receiving server generation", conn.Stats())
		}
	})
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	return server
}

func messageCapacityCountersUnchanged(before, after neta.Stats, ownerBytesDelta uint64) bool {
	return after.SessionQueueFull == before.SessionQueueFull && after.OwnerQueueFull == before.OwnerQueueFull && after.SessionQueueBytesFull == before.SessionQueueBytesFull && after.OwnerQueueBytesFull == before.OwnerQueueBytesFull+ownerBytesDelta
}

func TestPhase2PublicOwnerBytesAcrossSessionsAndIndependentServer(t *testing.T) {
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	bound := make(chan neta.Connection, 3)
	server := messageNewServer(t, neta.Handlers{
		OnBound: func(conn neta.Connection) {
			bound <- conn
			if conn.Info().Peer.SystemID != "destination" {
				<-release
			}
		},
		OnRequest: configEcho,
	}, map[string]bool{"fill-a": true, "fill-b": true, "destination": true})
	independent := messageNewServer(t, neta.Handlers{OnRequest: configEcho}, map[string]bool{"independent": true})
	first := messageClient(t, server.Addr().String(), "fill-a", true)
	second := messageClient(t, server.Addr().String(), "fill-b", true)
	destination := messageClient(t, server.Addr().String(), "destination", true)
	other := messageClient(t, independent.Addr().String(), "independent", true)
	var destinationConn neta.Connection
	var receiving []neta.Connection
	for i := 0; i < 3; i++ {
		conn := configReceive(t, bound)
		receiving = append(receiving, conn)
		if conn.Info().Peer.SystemID == "destination" {
			destinationConn = conn
		}
	}
	if destinationConn.Info().ID == 0 {
		t.Fatal("missing destination generation")
	}
	t.Cleanup(func() {
		for _, conn := range receiving {
			messageWaitStats(t, conn.Stats, messageResourcesEmpty)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fill := bytes.Repeat([]byte{0x5c}, messageFrameBytes/2-10)
	completed := make(chan messageResult, 4)
	var callbacks atomic.Int32
	for _, client := range []*neta.Client{first, second} {
		if err := client.RequestAsync(ctx, fill, func(response neta.Response, err error) {
			callbacks.Add(1)
			completed <- messageResult{response, err}
		}); err != nil {
			t.Fatal(err)
		}
	}
	before := messageWaitStats(t, server.Stats, func(stats neta.Stats) bool {
		return stats.InboundQueueBytes == messageFrameBytes && stats.InboundQueueFrames == 2
	})
	localBefore := destinationConn.Stats()
	if localBefore.InboundQueueFrames != 0 || localBefore.InboundQueueBytes != 0 {
		t.Fatalf("destination session was not empty: %+v", localBefore)
	}
	payload := []byte("owner-byte-boundary")
	busy, err := destination.Request(ctx, payload)
	if err != nil || busy.Status != neta.StatusBusy || len(busy.Payload) != 0 || busy.Sequence == 0 {
		t.Fatalf("explicitly agreed overload did not return correlated bodyless Busy: response=%+v error=%v", busy, err)
	}
	after := messageWaitStats(t, server.Stats, func(stats neta.Stats) bool { return stats.BusySent == before.BusySent+1 })
	localAfter := destinationConn.Stats()
	if !messageCapacityCountersUnchanged(before, after, 1) || !messageCapacityCountersUnchanged(localBefore, localAfter, 1) || after.InboundQueueFrames != 2 || after.InboundQueueBytes != messageFrameBytes || after.BusyDropped != before.BusyDropped {
		t.Fatalf("owner byte rejection changed another cause or queue: before=%+v after=%+v sessionBefore=%+v sessionAfter=%+v", before, after, localBefore, localAfter)
	}
	otherBefore := independent.Stats()
	accepted, err := other.Request(ctx, payload)
	if err != nil || accepted.Status != neta.StatusOK || !bytes.Equal(accepted.Payload, payload) {
		t.Fatalf("independent Server shared the first owner's capacity: response=%+v error=%v", accepted, err)
	}
	otherAfter := independent.Stats()
	if !messageCapacityCountersUnchanged(otherBefore, otherAfter, 0) {
		t.Fatalf("independent Server changed capacity counters: before=%+v after=%+v", otherBefore, otherAfter)
	}
	unblock()
	for i := 0; i < 2; i++ {
		result := configReceive(t, completed)
		if result.err != nil || result.response.Status != neta.StatusOK || !bytes.Equal(result.response.Payload, fill) {
			t.Fatalf("accepted filler did not complete: status=%d length=%d error=%v", result.response.Status, len(result.response.Payload), result.err)
		}
	}
	messageWaitStats(t, server.Stats, messageResourcesEmpty)
	messageWaitStats(t, first.Stats, messageResourcesEmpty)
	messageWaitStats(t, second.Stats, messageResourcesEmpty)
	if callbacks.Load() != 2 {
		t.Fatalf("accepted fillers produced %d completions", callbacks.Load())
	}
	recovered, err := destination.Request(ctx, payload)
	if err != nil || recovered.Status != neta.StatusOK || !bytes.Equal(recovered.Payload, payload) {
		t.Fatalf("owner did not recover after queue release: response=%+v error=%v", recovered, err)
	}
	messageWaitStats(t, server.Stats, messageResourcesEmpty)
	if !messageCapacityCountersUnchanged(after, server.Stats(), 0) {
		t.Fatal("recovered admission added another capacity rejection")
	}
}

func TestPhase2PublicOldReplyAndTokenCannotReachReplacement(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, version := range []neta.ProtocolVersion{neta.ProtocolV1, neta.ProtocolV2} {
			t.Run(fmt.Sprintf("%s/V%d", role, version), func(t *testing.T) {
				requests := make(chan neta.IncomingRequest, 4)
				endpoint := newMessageEndpoint(t, role, version, neta.SessionConfig{}, neta.OwnerLimits{}, neta.Handlers{
					OnRequest: func(req neta.IncomingRequest) { requests <- req },
				})
				unrelated := newMessageEndpoint(t, role, version, neta.SessionConfig{}, neta.OwnerLimits{}, neta.Handlers{})
				oldPeer, oldConn := endpoint.connectRaw(t)
				messageWrite(t, oldPeer, 0x02, 501, []byte("old-generation"))
				old := configReceive(t, requests)
				token := old.ResponseToken()
				if err := unrelated.respond(token, []byte("wrong-owner")); !errors.Is(err, neta.ErrInvalidToken) {
					t.Fatalf("token accepted by another owner: %v", err)
				}
				oldConn.Close()
				_ = oldPeer.Close()
				messageWaitStats(t, endpoint.stats, func(stats neta.Stats) bool {
					return stats.ActiveSessions == 0 && stats.PendingBinds == 0 && messageResourcesEmpty(stats)
				})
				freshPeer, freshConn := endpoint.connectRaw(t)
				if freshConn.Info().ID == oldConn.Info().ID || freshConn.Info().Peer.SystemID != oldConn.Info().Peer.SystemID || oldConn.Info().State != "closed" {
					t.Fatalf("generation identity not replaced: old=%+v fresh=%+v", oldConn.Info(), freshConn.Info())
				}
				if err := old.Reply([]byte("late-reply"), neta.StatusOK); !errors.Is(err, neta.ErrClosed) {
					t.Fatalf("old Reply did not fail as closed: %v", err)
				}
				if err := endpoint.respond(token, []byte("late-token")); !errors.Is(err, neta.ErrClosed) {
					t.Fatalf("old token did not fail as closed: %v", err)
				}
				oldConn.Close()
				messageWrite(t, freshPeer, 0x02, 601, []byte("new-generation"))
				fresh := configReceive(t, requests)
				if fresh.Conn.Info().ID != freshConn.Info().ID || fresh.Sequence != 601 || !bytes.Equal(fresh.Payload, []byte("new-generation")) {
					t.Fatalf("new request delivered to another generation: %+v", fresh)
				}
				if err := fresh.Reply([]byte("new-generation"), neta.StatusOK); err != nil {
					t.Fatal(err)
				}
				messageWantFrame(t, messageRead(t, freshPeer), 0x82, 0, 601, []byte("new-generation"))
				messageWrite(t, freshPeer, 0x04, 602, nil)
				messageWantFrame(t, messageRead(t, freshPeer), 0x84, 0, 602, nil)
				messageWaitStats(t, endpoint.stats, messageResourcesEmpty)
				if freshConn.Info().State != "bound" {
					t.Fatal("old handle closed the replacement")
				}
			})
		}
	}
}
