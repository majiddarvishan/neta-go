package core

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

// TestSessionInboundFrameOverflow fills one queue behind a blocked handler.
// It checks the default close, the normal frame deadline for a partial refused
// request, and the busy reply, keepalive and completion on a healthy opt-in bind.
func TestSessionInboundFrameOverflow(t *testing.T) {
	tests := []struct {
		name   string
		reject bool
		short  bool
	}{
		{name: "default closes"},
		{name: "opt-in keeps the bind", reject: true},
		{name: "partial request still times out", reject: true, short: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			//NOTE: Keep one request running so the next request fills the only queue slot.
			started := make(chan struct{})
			release := make(chan struct{})
			releaseHandler := sync.OnceFunc(func() { close(release) })
			defer releaseHandler()
			options := []SessionOption{WithMaxIncomingApplicationFrames(1)}
			if tt.reject {
				options = append(options, WithRejectOverloadedRequests())
			}
			if tt.short {
				options = append(options, WithFrameAssemblyTimeout(100*time.Millisecond))
			}
			handled := make(chan uint32, 4)
			closed := make(chan error, 1)
			server := newLifecycleTestServer(t,
				WithServerSessionOptions(options...),
				WithServerOnRequestHandler(func(_ string, req Request) {
					//NOTE: Block only the first callback. Leave room to record any unexpected dispatch.
					if req.Sequence == 2 {
						close(started)
						<-release
					}
					handled <- req.Sequence
				}),
				WithServerOnCloseHandler(func(_ string, cause error, _ SessionDiagnostics) { closed <- cause }),
			)

			//NOTE: Use one two-way connection for the requests, the replies and the keepalive.
			const systemID = "overflow"
			peer, bind := bindLifecyclePeer(t, server.Addr().String(), systemID)
			defer peer.Close()
			if bind.Header.Command != wire.CommandBindResponse || bind.Header.Status != wire.StatusOK {
				t.Fatalf("Bind Response = %+v", bind.Header)
			}
			waitConnections(t, server, 1)
			writeRequest := func(sequence uint32, payload string) {
				//NOTE: Write complete frames so any close comes from admission, not a read deadline.
				t.Helper()
				frame, err := wire.EncodeStreamRequest(sequence, []byte(payload))
				if err != nil {
					t.Fatal(err)
				}
				writeWireFrame(t, peer, frame)
			}
			writeRequest(2, "running")
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("first callback did not start")
			}
			writeRequest(3, "queued")

			//NOTE: Leave a server-originated request waiting for its reply across the overflow.
			results := make(chan requestResult, 1)
			sequence, err := server.SendRequest(systemID, []byte("outbound"), func(response Response, err error) {
				results <- requestResult{response: response, err: err}
			})
			if err != nil {
				t.Fatal(err)
			}
			if frame := readWireFrame(t, peer); frame.Header.Sequence != sequence ||
				frame.Header.Command != wire.CommandStreamRequest || string(frame.Body) != "outbound" {
				t.Fatalf("outbound request = %+v", frame)
			}
			if tt.short {
				//NOTE: Send a valid header and just one body byte. The receiver must not answer before the complete frame.
				frame, err := wire.EncodeStreamRequest(4, []byte("overloaded"))
				if err != nil {
					t.Fatal(err)
				}
				writeWireFrame(t, peer, frame[:wire.HeaderSize+1])
				if err := peer.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
					t.Fatal(err)
				}
				if reply, err := readInteropFrame(peer); err == nil {
					t.Fatalf("partial request unexpectedly received reply %+v", reply)
				}
			} else {
				//NOTE: Send the whole refused request so the receiver can answer after draining it.
				writeRequest(4, "overloaded")
			}

			//NOTE: Both the default policy and a failed frame assembly still close the connection.
			if !tt.reject || tt.short {
				var wantCause error = ErrCapacity
				if tt.short {
					wantCause = context.DeadlineExceeded
				}
				select {
				case cause := <-closed:
					if !errors.Is(cause, wantCause) {
						t.Fatalf("close cause = %v; want %v", cause, wantCause)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("connection did not close")
				}

				//NOTE: The server keeps this evidence even after removing the closed connection.
				if got := server.Stats().InboundFrameLimitRefusals; got != 1 {
					t.Fatalf("inbound frame-limit refusals after close = %d; want 1", got)
				}
				return
			}

			//NOTE: A bodyless busy reply must identify only the request that was refused.
			busy := readWireFrame(t, peer)
			if busy.Header.Command != wire.CommandStreamResponse || busy.Header.Sequence != 4 ||
				busy.Header.Status != 0xFE || len(busy.Body) != 0 {
				t.Fatalf("busy reply = %+v", busy)
			}

			//NOTE: Send the delayed reply and a keepalive while the first callback still owns its slot.
			reply, err := wire.EncodeStreamResponse(sequence, wire.StatusOK, []byte("completed"))
			if err != nil {
				t.Fatal(err)
			}
			probe, err := wire.EncodeEnquireLinkRequest(5)
			if err != nil {
				t.Fatal(err)
			}
			writeWireFrame(t, peer, reply)
			writeWireFrame(t, peer, probe)
			if frame := readWireFrame(t, peer); frame.Header.Command != wire.CommandEnquireLinkResponse ||
				frame.Header.Sequence != 5 {
				t.Fatalf("keepalive reply = %+v", frame)
			}
			select {
			case got := <-results:
				if got.err != nil || got.response.Sequence != sequence ||
					got.response.Status != StatusOK || string(got.response.Payload) != "completed" {
					t.Fatalf("completion = %+v", got)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("in-flight request did not complete")
			}

			//NOTE: Exactly one request should still be queued after the reader passed the refused frame.
			info, bound := server.Connection(systemID)
			if !bound || info.Stats.QueuedInboundFrames != 1 {
				t.Fatalf("connection after overflow = %+v, bound = %t", info, bound)
			}
			if got := server.Stats().InboundFrameLimitRefusals; got != 1 {
				t.Fatalf("inbound frame-limit refusals on live bind = %d; want 1", got)
			}

			//NOTE: After releasing the worker, the queued and new requests must both run, with no callback for sequence 4.
			releaseHandler()
			for _, want := range []uint32{2, 3, 6} {
				//NOTE: Give the queued request time to leave the only slot before reusing that slot.
				if want == 6 {
					writeRequest(6, "recovered")
				}
				select {
				case got := <-handled:
					if got != want {
						t.Fatalf("callback sequence = %d; want %d", got, want)
					}
				case <-time.After(2 * time.Second):
					t.Fatalf("callback for sequence %d did not run", want)
				}
			}
		})
	}
}

// TestSessionBusyReplyAllowance pauses the writer on a pipe while the reader
// refuses more requests than it can answer. A real server handles both sides of
// admission: it must count each refusal, keep serving control and application
// traffic, and reuse a reply slot once the writer has drained the FIFO.
func TestSessionBusyReplyAllowance(t *testing.T) {
	//NOTE: Use an unbuffered transport to hold an in-progress write without relying on TCP buffer sizes.
	local, peer := net.Pipe()
	listener := &overflowPipeListener{conn: make(chan net.Conn, 1), done: make(chan struct{})}
	listener.conn <- local
	defer local.Close()
	defer peer.Close()

	//NOTE: Block the first callback so one later request fills the incoming queue.
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	server, err := NewServer(
		WithServerListener(listener),
		WithServerSessionOptions(
			WithMaxIncomingApplicationFrames(1),
			WithMaxOutgoingApplicationFrames(1),
			WithMaxQueuedControlBytes(32),
			WithRejectOverloadedRequests(),
			WithEnquireLinkIdleInterval(0),
		),
		WithServerOnRequestHandler(func(_ string, req Request) {
			//NOTE: Keep one worker occupied; the writer and reader must progress on their own.
			if req.Sequence == 2 {
				close(started)
				<-release
			}
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		//NOTE: Bound teardown even if a failed assertion leaves the peer unable to unbind.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Stop(ctx)
	})

	//NOTE: Complete a real two-way bind over the pipe before asking the server to send.
	const systemID = "busy-pipe"
	bind, err := wire.EncodeBindRequest(1, wire.Bind{Type: wire.BindBiDirectional, SystemID: systemID})
	if err != nil {
		t.Fatal(err)
	}
	writeWireFrame(t, peer, bind)
	if frame := readWireFrame(t, peer); frame.Header.Command != wire.CommandBindResponse || frame.Header.Status != wire.StatusOK {
		t.Fatalf("Bind Response = %+v", frame)
	}
	waitConnections(t, server, 1)

	//NOTE: Keep a tracked server Request on the wire. Its reply will mark the end of the inbound burst.
	completed := make(chan error, 1)
	tracked, err := server.SendRequest(systemID, nil, func(_ Response, err error) { completed <- err })
	if err != nil {
		t.Fatal(err)
	}
	if frame := readWireFrame(t, peer); frame.Header.Command != wire.CommandStreamRequest || frame.Header.Sequence != tracked {
		t.Fatalf("tracked request = %+v", frame)
	}

	//NOTE: Put one Request in the callback and one behind it before triggering overload.
	writeRequest := func(sequence uint32) {
		//NOTE: Include a body to exercise the reader's discard path.
		t.Helper()
		frame, err := wire.EncodeStreamRequest(sequence, []byte("body"))
		if err != nil {
			t.Fatal(err)
		}
		writeWireFrame(t, peer, frame)
	}
	writeRequest(2)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first callback did not start")
	}
	writeRequest(3)
	writeRequest(4)

	//NOTE: Read only one byte. This proves one busy reply is still owned by the writer when the allowance fills.
	var firstBusy [wire.HeaderSize]byte
	if err := peer.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(peer, firstBusy[:1]); err != nil {
		t.Fatalf("first busy reply did not reach the writer: %v", err)
	}
	normal, err := server.SendNoWait(systemID, []byte("normal"))
	if err != nil {
		t.Fatalf("busy reply used the only normal frame slot: %v", err)
	}

	//NOTE: Fill the remaining busy slots and send one extra, then prove the blocked writer did not stop the reader.
	const lastBusy = 131 // Sequences 4 through 131 use the 128 documented slots.
	for sequence := uint32(5); sequence <= lastBusy+1; sequence++ {
		writeRequest(sequence)
	}
	const probeSequence = 200
	probe, err := wire.EncodeEnquireLinkRequest(probeSequence)
	if err != nil {
		t.Fatal(err)
	}
	marker, err := wire.EncodeStreamResponse(tracked, wire.StatusOK, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeWireFrame(t, peer, probe)
	writeWireFrame(t, peer, marker)
	select {
	case err := <-completed:
		if err != nil {
			t.Fatalf("tracked request completion: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the stalled writer blocked progress in the reader")
	}
	if got := server.Stats().BusyResponsesDropped; got != 1 {
		t.Fatalf("busy replies dropped = %d, want 1", got)
	}
	if got := server.Stats().InboundFrameLimitRefusals; got != 129 {
		t.Fatalf("inbound frame-limit refusals = %d; want 129, including the dropped reply", got)
	}

	//NOTE: Resume reads. The keepalive outranks queued data, and busy replies keep their place behind the normal write.
	if _, err := io.ReadFull(peer, firstBusy[1:]); err != nil {
		t.Fatal(err)
	}
	assertBusy := func(header wire.Header, sequence uint32) {
		//NOTE: A busy reply must be bodyless and identify the original refused Request.
		t.Helper()
		if header.Command != wire.CommandStreamResponse || header.Status != wire.CommandStatus(StatusBusy) ||
			header.Sequence != sequence || header.Length != wire.HeaderSize {
			t.Fatalf("busy reply for %d = %+v", sequence, header)
		}
	}
	header, err := wire.ParseHeader(firstBusy[:])
	if err != nil {
		t.Fatal(err)
	}
	assertBusy(header, 4)
	if frame := readWireFrame(t, peer); frame.Header.Command != wire.CommandEnquireLinkResponse ||
		frame.Header.Sequence != probeSequence {
		t.Fatalf("keepalive reply = %+v", frame)
	}
	if frame := readWireFrame(t, peer); frame.Header.Sequence != normal ||
		frame.Header.Command != wire.CommandStreamRequest || string(frame.Body) != "normal" {
		t.Fatalf("normal request queued behind first busy reply = %+v", frame)
	}
	for sequence := uint32(5); sequence <= lastBusy; sequence++ {
		assertBusy(readWireFrame(t, peer).Header, sequence)
	}

	//NOTE: A new refusal must receive a reply before Unbind. A late reply for the dropped request would fail this order.
	writeRequest(lastBusy + 2)
	const unbindSequence = 201
	unbind, err := wire.EncodeUnbindRequest(unbindSequence)
	if err != nil {
		t.Fatal(err)
	}
	writeWireFrame(t, peer, unbind)
	assertBusy(readWireFrame(t, peer).Header, lastBusy+2)
	if frame := readWireFrame(t, peer); frame.Header.Command != wire.CommandUnbindResponse ||
		frame.Header.Sequence != unbindSequence {
		t.Fatalf("Unbind Response = %+v", frame)
	}
}

// overflowPipeListener gives the real Server a pipe instead of a TCP socket so
// the test can stop the writer at an exact byte.
type overflowPipeListener struct {
	conn chan net.Conn
	done chan struct{}
	once sync.Once
}

func (l *overflowPipeListener) Accept() (net.Conn, error) {
	//NOTE: Let the accept loop wait for Stop after it has consumed the pipe.
	select {
	case conn := <-l.conn:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *overflowPipeListener) Close() error {
	//NOTE: Signal Stop once so repeated Close calls are harmless.
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *overflowPipeListener) Addr() net.Addr {
	//NOTE: Report the in-process transport instead of advertising a real socket.
	return &net.UnixAddr{Name: "overflow-pipe", Net: "pipe"}
}
