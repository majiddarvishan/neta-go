package gofirst

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func TestPhase2HandoffRetainsProducerResponsibility(t *testing.T) {
	r := phase2Registry(t, bindLimits{maxPreBind: 1}, false)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	result := make(chan error, 1)
	cfg := phase2ServerConfig(t, nil)
	go func() {
		result <- runAccept(r, listener, cfg, func(conn connection) {
			conn.close()
			close(entered)
			<-release
		})
	}()
	peer, err := net.DialTimeout("tcp", listener.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	phase2SendBind(t, peer, version2, "peer")
	if _, err := readBind(peer, wire.CommandBindResponse); err != nil {
		t.Fatal(err)
	}
	phase2Receive(t, entered)
	phase2Counts(t, r, 1, 0, 0)
	r.stop()
	if err := phase2Receive(t, result); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.waitQuiescent(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("quiescence completed while handoff was still running")
	}
	unblock()
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	if err := r.waitQuiescent(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestPhase2NilDialResultDoesNotPanic(t *testing.T) {
	r := phase2Registry(t, bindLimits{}, false)
	cfg := phase2ClientConfig(t, version2, func(context.Context, string, string) (net.Conn, error) { return nil, nil })
	client := connector{owner: r, config: cfg}
	if _, err := client.connect(context.Background()); !errors.Is(err, errInvalidConfig) {
		t.Fatalf("nil Dial result error=%v", err)
	}
	phase2Counts(t, r, 0, 0, 0)
}

func TestPhase2AcceptClosesConnectionReturnedWithError(t *testing.T) {
	for _, temporary := range []bool{false, true} {
		t.Run(fmt.Sprintf("temporary=%v", temporary), func(t *testing.T) {
			r := phase2Registry(t, bindLimits{}, false)
			socket, peer := net.Pipe()
			defer peer.Close()
			closed := make(chan struct{}, 1)
			wrapped := closeProbeConn{socket, func() {
				r.mu.Lock()
				r.mu.Unlock()
				closed <- struct{}{}
			}}
			listener := &phase2Listener{closed: make(chan struct{})}
			listener.accept = func() (net.Conn, error) {
				if listener.calls.Load() == 1 {
					return wrapped, phase2AcceptError{temporary}
				}
				<-listener.closed
				return nil, net.ErrClosed
			}
			cfg := phase2ServerConfig(t, nil)
			result := make(chan error, 1)
			go func() {
				result <- runAccept(r, listener, cfg, func(connection) { t.Error("publication on Accept error") })
			}()
			phase2Receive(t, closed)
			if temporary {
				r.stop()
			}
			if err := phase2Receive(t, result); (err == nil) != temporary {
				t.Fatalf("unexpected Accept result: %v", err)
			}
			if _, err := socket.Write(nil); !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("Accept connection leaked: %v", err)
			}
		})
	}
}

func TestPhase2CloseCompletionPrecedesCloseEvent(t *testing.T) {
	r := phase2Registry(t, bindLimits{}, true)
	socket, peer := net.Pipe()
	defer peer.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	wrapped := closeProbeConn{socket, func() { close(entered); <-release }}
	e, err := r.begin(context.Background(), wrapped, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conn := phase2Publish(t, e, "peer")
	go conn.close()
	phase2Receive(t, entered)
	r.stop()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.waitQuiescent(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("quiescence ignored network close in progress")
	}
	r.mu.Lock()
	queued := len(r.closeEvents)
	r.mu.Unlock()
	if queued != 0 {
		t.Fatal("close event published before socket Close completed")
	}
	unblock()
	phase2Receive(t, e.done)
	event, err := r.takeClose(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	event.complete()
}
