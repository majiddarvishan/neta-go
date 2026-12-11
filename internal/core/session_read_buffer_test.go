package core

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/v2/internal/wire"
)

// TestBufferedReaderStillTimesOutTrailingPartialFrame sends one complete
// Enquire Link Request and the first bytes of another Frame in the same write.
// The complete Frame is served from the read buffer without a deadline; the
// trailing partial Frame must still fail the absolute Frame Assembly deadline.
func TestBufferedReaderStillTimesOutTrailingPartialFrame(t *testing.T) {
	local, peer := net.Pipe()
	defer peer.Close()
	config := defaultSessionConfig()
	config.frameAssemblyTimeout = 40 * time.Millisecond
	config.enquireLinkIdleInterval = 0
	session := newTestBoundSession(local, config, &testSessionDispatcher{}, sessionHandlers{})

	probe, err := wire.EncodeEnquireLinkRequest(7)
	if err != nil {
		t.Fatal(err)
	}
	partial := append(append([]byte(nil), probe...), 0, 0, 0)
	go func() { _, _ = peer.Write(partial) }()

	response := readWireFrame(t, peer)
	if response.Header.Command != wire.CommandEnquireLinkResponse || response.Header.Sequence != 7 {
		t.Fatalf("unexpected response to buffered complete Frame: %+v", response.Header)
	}
	waitDone(t, session)
	if !errors.Is(session.Err(), context.DeadlineExceeded) {
		t.Fatalf("expected frame assembly deadline, got %v", session.Err())
	}
}
