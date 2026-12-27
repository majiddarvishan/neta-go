package gofirst

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

type phase2TimedWriteConn struct {
	net.Conn
	entered chan struct{}
}

func (c *phase2TimedWriteConn) Write(frame []byte) (int, error) {
	if len(frame) >= wire.HeaderSize && frame[4] == byte(wire.CommandStreamRequest) {
		c.entered <- struct{}{}
	}
	return c.Conn.Write(frame)
}

func TestPhase2RequestTimeoutWhileWriterBlockedKeepsBufferCredit(t *testing.T) {
	socket, peer := net.Pipe()
	writing := &phase2TimedWriteConn{Conn: socket, entered: make(chan struct{}, 1)}
	requestTimeout, writeTimeout, idle := 20*time.Millisecond, time.Minute, time.Duration(0)
	client, err := NewClient(ClientConfig{
		Address: "pipe:1", SystemID: "timer-peer",
		DialContext: func(context.Context, string, string) (net.Conn, error) { return writing, nil },
		Session:     SessionConfig{RequestTimeout: &requestTimeout, WriteTimeout: &writeTimeout, EnquireIdle: &idle},
		Handlers:    Handlers{OnRequest: func(IncomingRequest) {}},
	})
	if err != nil {
		_ = socket.Close()
		_ = peer.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = peer.Close()
		client.owner.shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.WaitCallbacks(ctx); err != nil {
			t.Errorf("timer cleanup: %v", err)
		}
	})
	binding := make(chan error, 1)
	go func() { binding <- phase2AnswerClient(peer, version2, wire.BindBiDirectional) }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := phase2Receive(t, binding); err != nil {
		t.Fatal(err)
	}
	payload := []byte("independent request deadline")
	expected := bytes.Clone(payload)
	result := make(chan error, 1)
	go func() {
		_, err := client.Request(context.Background(), payload)
		result <- err
	}()
	phase2Receive(t, writing.entered)
	err = phase2Receive(t, result)
	var requestError *RequestError
	if !errors.Is(err, ErrRequestTimeout) || !errors.As(err, &requestError) || requestError.SendState != Unknown {
		t.Fatalf("blocked writer suppressed request deadline or lost send state: %v", err)
	}
	conn, ok := client.Connection()
	if !ok || conn.Info().State != "bound" {
		t.Fatal("request timeout closed the still-writing connection")
	}
	for _, stats := range []Stats{client.Stats(), conn.Stats()} {
		if stats.Pending != 0 || stats.ResponseBytes != 0 || stats.AsyncSlots != 0 || stats.OutboundQueueFrames != 0 || stats.OutboundQueueBytes != 0 || stats.ApplicationBytes != int64(wire.HeaderSize+len(payload)) || stats.RequestTimeouts != 1 {
			t.Fatalf("buffer credit released before blocked write ended: %+v", stats)
		}
	}
	for i := range payload {
		payload[i] = 0xff
	}
	if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var headerBytes [wire.HeaderSize]byte
	if _, err := io.ReadFull(peer, headerBytes[:]); err != nil {
		t.Fatal(err)
	}
	header, err := wire.ParseHeader(headerBytes[:])
	if err != nil || header.Command != wire.CommandStreamRequest || header.Sequence == 0 || int(header.Length) != wire.HeaderSize+len(expected) {
		t.Fatalf("delayed frame header=%+v error=%v", header, err)
	}
	actual := make([]byte, len(expected))
	if _, err := io.ReadFull(peer, actual); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, expected) {
		t.Fatal("caller reuse changed the buffer of the timed-out, still-writing request")
	}
	r := client.owner.connector.owner
	phase2AwaitRegistry(t, r, func() bool { return r.messages.used.ApplicationBytes == 0 })
	conn.Close()
	client.owner.shutdown()
	if err := client.WaitCallbacks(ctx); err != nil {
		t.Fatal(err)
	}
	stats := client.Stats()
	if stats.ActiveSessions != 0 || stats.PendingBinds != 0 || stats.InboundQueueFrames != 0 || stats.OutboundQueueFrames != 0 || stats.Pending != 0 || stats.AsyncSlots != 0 || stats.InboundQueueBytes != 0 || stats.OutboundQueueBytes != 0 || stats.ResponseBytes != 0 || stats.ApplicationBytes != 0 {
		t.Fatalf("timer or writer left resource credit after cleanup: %+v", stats)
	}
}
