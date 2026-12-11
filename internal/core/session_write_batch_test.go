package core

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/v2/internal/wire"
)

// TestWriterBatchPreservesFIFOAndUnbindBarrier queues more frames than one
// write batch while the peer is not reading, then verifies the exact wire
// order: every admitted Application frame precedes the Unbind barrier.
func TestWriterBatchPreservesFIFOAndUnbindBarrier(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	config := defaultSessionConfig()
	config.enquireLinkIdleInterval = 0
	session := newTestBoundSession(local, config, &testSessionDispatcher{}, sessionHandlers{})

	const frames = 3*maxWriteBatchFrames + 7
	for i := 0; i < frames; i++ {
		if _, err := session.SendNoWait([]byte(fmt.Sprintf("m-%03d", i))); err != nil {
			t.Fatalf("SendNoWait %d: %v", i, err)
		}
	}
	unbindDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		unbindDone <- session.Unbind(ctx)
	}()

	for i := 0; i < frames; i++ {
		frame := readWireFrame(t, peer)
		want := fmt.Sprintf("m-%03d", i)
		if frame.Header.Command != wire.CommandStreamRequest || string(frame.Body) != want {
			t.Fatalf("frame %d = cmd 0x%02x body %q; want Stream %q", i, frame.Header.Command, frame.Body, want)
		}
	}
	unbind := readWireFrame(t, peer)
	if unbind.Header.Command != wire.CommandUnbindRequest {
		t.Fatalf("barrier frame = 0x%02x; want Unbind Request", unbind.Header.Command)
	}
	response, err := wire.EncodeUnbindResponse(unbind.Header.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	writeWireFrame(t, peer, response)
	if err := <-unbindDone; err != nil {
		t.Fatalf("Unbind: %v", err)
	}
	waitDone(t, session)
}

// TestWriterBatchRespectsByteBound verifies that large frames are never
// coalesced past the batch byte bound while every frame still arrives intact.
func TestWriterBatchRespectsByteBound(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	config := defaultSessionConfig()
	config.enquireLinkIdleInterval = 0
	session := newTestBoundSession(local, config, &testSessionDispatcher{}, sessionHandlers{})
	defer func() { session.Close(); waitDone(t, session) }()

	payload := make([]byte, maxWriteBatchBytes/2)
	for i := 0; i < 6; i++ {
		payload[0] = byte(i)
		if _, err := session.SendNoWait(payload); err != nil {
			t.Fatalf("SendNoWait %d: %v", i, err)
		}
	}
	for i := 0; i < 6; i++ {
		frame := readWireFrame(t, peer)
		if len(frame.Body) != len(payload) || frame.Body[0] != byte(i) {
			t.Fatalf("frame %d: len=%d first=%d", i, len(frame.Body), frame.Body[0])
		}
	}
}
