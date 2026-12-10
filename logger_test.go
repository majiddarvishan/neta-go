package neta

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestOptionalLoggerRecordsLifecycle(t *testing.T) {
	var serverLog, clientLog lockedBuffer
	server := startEchoServer(t, WithServerLogger(slog.New(slog.NewTextHandler(&serverLog, nil))))
	client := connectTestClient(t, server, "logged-client", WithClientLogger(slog.New(slog.NewTextHandler(&clientLog, nil))))
	session, _ := client.CurrentSession()
	session.Close()
	<-session.Done()

	waitFor := func(buf *lockedBuffer, want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if strings.Contains(buf.String(), want) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("log %q missing %q", buf.String(), want)
	}
	waitFor(&clientLog, "neta: client bound")
	waitFor(&clientLog, "neta: client session closed")
	waitFor(&serverLog, "neta: session bound")
	waitFor(&serverLog, "system_id=logged-client")
	waitFor(&serverLog, "neta: session closed")
}
