package gofirst

import (
	"fmt"
	"io"
	"net"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func startBoundControls(conn connection, settings SessionConfig) {
	if conn.handle == nil {
		return
	}
	conn.handle.mu.Lock()
	entry := conn.handle.entry
	conn.handle.mu.Unlock()
	if entry == nil {
		return
	}
	entry.mu.Lock()
	r := entry.owner
	r.mu.Lock()
	if entry.closed || r.stopped || entry.monitoring {
		r.mu.Unlock()
		entry.mu.Unlock()
		return
	}
	entry.monitoring = true
	r.readers++
	socket := entry.conn
	if entry.messages != nil {
		r.writers++
		r.timers++
	}
	r.signalLocked()
	r.mu.Unlock()
	entry.mu.Unlock()
	go func() {
		defer func() {
			r.mu.Lock()
			r.readers--
			r.signalLocked()
			r.mu.Unlock()
		}()
		if entry.messages != nil {
			go entry.writeMessages(socket)
			go entry.runMessageTimers()
			entry.finish(entry.readMessages(socket))
		} else {
			entry.finish(runBoundControls(socket, *settings.FrameAssemblyTimeout, *settings.WriteTimeout))
		}
	}()
}

// Only the connection-phase control subset lives here; Stream admission is separate.
func runBoundControls(socket net.Conn, assembly, writing time.Duration) error {
	for {
		var bytes [wire.HeaderSize]byte
		if _, err := io.ReadFull(socket, bytes[:1]); err != nil {
			return err
		}
		if err := socket.SetReadDeadline(time.Now().Add(assembly)); err != nil {
			return err
		}
		if _, err := io.ReadFull(socket, bytes[1:]); err != nil {
			return err
		}
		header, err := wire.ParseHeader(bytes[:])
		if err != nil {
			return fmt.Errorf("%w: %v", errProtocol, err)
		}
		if header.Length != wire.HeaderSize || header.Sequence == 0 || header.Status != wire.StatusOK {
			return errProtocol
		}
		if err := socket.SetReadDeadline(time.Time{}); err != nil {
			return err
		}
		var response []byte
		switch header.Command {
		case wire.CommandEnquireLinkRequest:
			response, err = wire.EncodeEnquireLinkResponse(header.Sequence)
		case wire.CommandUnbindRequest:
			response, err = wire.EncodeUnbindResponse(header.Sequence)
		default:
			return errProtocol
		}
		if err != nil {
			return err
		}
		if err := socket.SetWriteDeadline(time.Now().Add(writing)); err != nil {
			return err
		}
		if err := writeBind(socket, response); err != nil {
			return err
		}
		if err := socket.SetWriteDeadline(time.Time{}); err != nil {
			return err
		}
		if header.Command == wire.CommandUnbindRequest {
			return errClosed
		}
	}
}
