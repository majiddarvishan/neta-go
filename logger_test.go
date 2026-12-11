package neta

import (
	"bytes"
	"context"
	"fmt"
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

// recordingLogger is a non-slog Logger implementation, standing in for an
// adapter around a third-party logging library.
type recordingLogger struct {
	mu      sync.Mutex
	records []string
}

func (l *recordingLogger) record(level, msg string, args []any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := level + " " + msg
	for i := 0; i+1 < len(args); i += 2 {
		line += fmt.Sprintf(" %v=%v", args[i], args[i+1])
	}
	l.records = append(l.records, line)
}

func (l *recordingLogger) Debug(msg string, args ...any) { l.record("DEBUG", msg, args) }
func (l *recordingLogger) Info(msg string, args ...any)  { l.record("INFO", msg, args) }
func (l *recordingLogger) Warn(msg string, args ...any)  { l.record("WARN", msg, args) }
func (l *recordingLogger) Error(msg string, args ...any) { l.record("ERROR", msg, args) }

func (l *recordingLogger) contains(want string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range l.records {
		if strings.Contains(line, want) {
			return true
		}
	}
	return false
}

func TestCustomLoggerRecordsLifecycle(t *testing.T) {
	serverLog, clientLog := &recordingLogger{}, &recordingLogger{}
	server := startEchoServer(t, WithServerLogger(serverLog))
	client := connectTestClient(t, server, "custom-logger-client", WithClientLogger(clientLog))
	session, _ := client.CurrentSession()
	session.Close()
	<-session.Done()

	waitFor := func(l *recordingLogger, want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if l.contains(want) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("custom logger missing %q", want)
	}
	waitFor(clientLog, "INFO neta: client bound")
	waitFor(clientLog, "INFO neta: client session closed")
	waitFor(serverLog, "INFO neta: session bound")
	waitFor(serverLog, "system_id=custom-logger-client")
	waitFor(serverLog, "INFO neta: session closed")
}

func TestNilLoggerValuesDisableLogging(t *testing.T) {
	var nilSlog *slog.Logger
	var nilCustom *recordingLogger
	for name, logger := range map[string]Logger{"untyped nil": nil, "nil *slog.Logger": nilSlog, "nil custom pointer": nilCustom} {
		if got := normalizeLogger(logger); got != nil {
			t.Fatalf("%s: normalizeLogger = %#v, want nil", name, got)
		}
	}
	// A typed nil *slog.Logger must not reach the runtime (it would panic on
	// the first lifecycle event).
	server := startEchoServer(t, WithServerLogger(nilSlog))
	client := connectTestClient(t, server, "nil-logger-client", WithClientLogger(nilSlog))
	session, _ := client.CurrentSession()
	session.Close()
	<-session.Done()
}

// TestServerStopReturnsAfterSessionClosedLog guards the ordering that lets a
// user close its logger right after Stop: the "session closed" record of
// every Session must be emitted before Server.Stop returns.
func TestServerStopReturnsAfterSessionClosedLog(t *testing.T) {
	for i := 0; i < 20; i++ {
		serverLog := &recordingLogger{}
		server := startEchoServer(t, WithServerLogger(serverLog))
		client := connectTestClient(t, server, "stop-order-client")
		session, _ := client.CurrentSession()
		session.Close() // server observes EOF concurrently with Stop below
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := server.Stop(ctx); err != nil {
			cancel()
			t.Fatalf("Stop: %v", err)
		}
		cancel()
		if !serverLog.contains("INFO neta: session closed") {
			t.Fatalf("iteration %d: Server.Stop returned before the session closed log", i)
		}
	}
}
