package gofirst

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

type phase2DeadlineObservation struct {
	readFinished, observed, deadline time.Time
}

type phase2DeadlineConn struct {
	net.Conn
	mu       sync.Mutex
	lastRead time.Time
	reads    chan phase2DeadlineObservation
	writes   chan phase2DeadlineObservation
}

func (c *phase2DeadlineConn) Read(bytes []byte) (int, error) {
	n, err := c.Conn.Read(bytes)
	c.mu.Lock()
	c.lastRead = time.Now()
	c.mu.Unlock()
	return n, err
}

func (c *phase2DeadlineConn) observe(deadline time.Time, channel chan phase2DeadlineObservation) {
	if !deadline.IsZero() {
		c.mu.Lock()
		observation := phase2DeadlineObservation{c.lastRead, time.Now(), deadline}
		c.mu.Unlock()
		channel <- observation
	}
}

func (c *phase2DeadlineConn) SetReadDeadline(deadline time.Time) error {
	c.observe(deadline, c.reads)
	return c.Conn.SetReadDeadline(deadline)
}

func (c *phase2DeadlineConn) SetWriteDeadline(deadline time.Time) error {
	c.observe(deadline, c.writes)
	return c.Conn.SetWriteDeadline(deadline)
}

func TestPhase2LiveSessionDeadlinesAreIndependentAndCopied(t *testing.T) {
	for _, swapped := range []bool{false, true} {
		t.Run(fmt.Sprint(swapped), func(t *testing.T) {
			assembly := []time.Duration{time.Second, 2 * time.Second}
			writing := []time.Duration{3 * time.Second, 4 * time.Second}
			if swapped {
				assembly[0], assembly[1] = assembly[1], assembly[0]
				writing[0], writing[1] = writing[1], writing[0]
			}
			var peers [2]net.Conn
			var reads, writes [2]chan phase2DeadlineObservation
			for i, role := range []string{"client", "server"} {
				reads[i], writes[i] = make(chan phase2DeadlineObservation, 1), make(chan phase2DeadlineObservation, 1)
				read, write := reads[i], writes[i]
				assemblyInput, writeInput := assembly[i], writing[i]
				session := SessionConfig{FrameAssemblyTimeout: &assemblyInput, WriteTimeout: &writeInput}
				peers[i], _, _ = phase2ControlPeer(t, role, session, func(conn net.Conn) net.Conn {
					return &phase2DeadlineConn{Conn: conn, reads: read, writes: write}
				}, nil, nil)
				assemblyInput, writeInput = 0, 0
			}
			for i, peer := range peers {
				request, err := wire.EncodeEnquireLinkRequest(91)
				if err != nil {
					t.Fatal(err)
				}
				if err := writeBind(peer, request[:1]); err != nil {
					t.Fatal(err)
				}
				read := phase2Receive(t, reads[i])
				if read.deadline.Before(read.readFinished.Add(assembly[i])) || read.deadline.After(read.observed.Add(assembly[i])) {
					t.Fatalf("assembly deadline ignored instance value %s: %+v", assembly[i], read)
				}
				if err := writeBind(peer, request[1:]); err != nil {
					t.Fatal(err)
				}
				write := phase2Receive(t, writes[i])
				if write.deadline.Before(write.readFinished.Add(writing[i])) || write.deadline.After(write.observed.Add(writing[i])) {
					t.Fatalf("write deadline ignored instance value %s: %+v", writing[i], write)
				}
				var response [wire.HeaderSize]byte
				if _, err := io.ReadFull(peer, response[:]); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestPhase2BoundControlRejectsInvalidHeaderBeforeBody(t *testing.T) {
	for _, tc := range []struct {
		name     string
		length   uint32
		command  byte
		status   byte
		sequence uint32
	}{
		{"too-short", 9, 0x04, 0, 1},
		{"too-long", wire.MaxFrameSize + 1, 0x04, 0, 1},
		{"control-body", 11, 0x04, 0, 1},
		{"zero-sequence", 10, 0x04, 0, 0},
		{"failed-status", 10, 0x04, 1, 1},
		{"unsolicited-response", 10, 0x84, 0, 1},
		{"stream-not-implemented", 10, 0x02, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket, peer := net.Pipe()
			defer peer.Close()
			result := make(chan error, 1)
			go func() {
				defer socket.Close()
				result <- runBoundControls(socket, time.Second, time.Second)
			}()
			var header [wire.HeaderSize]byte
			binary.BigEndian.PutUint32(header[:4], tc.length)
			header[4], header[5] = tc.command, tc.status
			binary.BigEndian.PutUint32(header[6:], tc.sequence)
			if err := writeBind(peer, header[:]); err != nil {
				t.Fatal(err)
			}
			if err := phase2Receive(t, result); !errors.Is(err, errProtocol) {
				t.Fatalf("invalid control accepted or read its missing body: %v", err)
			}
		})
	}
}

func TestPhase2BoundControlAssemblyAndWriteTimeouts(t *testing.T) {
	for _, stage := range []string{"assembly", "write"} {
		t.Run(stage, func(t *testing.T) {
			socket, peer := net.Pipe()
			defer peer.Close()
			result := make(chan error, 1)
			go func() {
				defer socket.Close()
				result <- runBoundControls(socket, 10*time.Millisecond, 10*time.Millisecond)
			}()
			request, err := wire.EncodeEnquireLinkRequest(1)
			if err != nil {
				t.Fatal(err)
			}
			if stage == "assembly" {
				request = request[:1]
			}
			if err := writeBind(peer, request); err != nil {
				t.Fatal(err)
			}
			var timeout net.Error
			if err := phase2Receive(t, result); !errors.As(err, &timeout) || !timeout.Timeout() {
				t.Fatalf("%s did not time out: %v", stage, err)
			}
		})
	}
}

func TestPhase2BoundMonitorStartsOnceAndSkipsClosedHandles(t *testing.T) {
	peer, owner, conn := phase2ControlPeer(t, "server", SessionConfig{}, nil, nil, nil)
	settings, err := normalizeSettings(SessionConfig{}, OwnerLimits{}, WorkerConfig{}, ReconnectConfig{})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		startBoundControls(conn, settings.session)
	}
	phase2AwaitRegistry(t, owner, func() bool { return owner.readers == 1 })
	conn.close()
	_ = peer.Close()
	phase2AwaitRegistry(t, owner, func() bool { return owner.readers == 0 })
	startBoundControls(conn, settings.session)
	startBoundControls(connection{}, settings.session)
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.readers != 0 {
		t.Fatal("monitor restarted on detached generation")
	}
}
