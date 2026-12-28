package gofirst

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func readBind(conn net.Conn, command wire.CommandID) (wire.Frame, error) {
	var bytes [wire.HeaderSize]byte
	if _, err := io.ReadFull(conn, bytes[:]); err != nil {
		return wire.Frame{}, err
	}
	header, err := wire.ParseHeader(bytes[:])
	if err != nil {
		return wire.Frame{}, fmt.Errorf("%w: %v", errProtocol, err)
	}
	if header.Command != command || header.Sequence == 0 || header.Length > wire.HeaderSize+21 || header.Status == 0xfe {
		return wire.Frame{}, errProtocol
	}
	body := make([]byte, int(header.Length)-wire.HeaderSize)
	if _, err := io.ReadFull(conn, body); err != nil {
		return wire.Frame{}, err
	}
	return wire.Frame{Header: header, Body: body}, nil
}

func writeBind(conn net.Conn, frame []byte) error {
	for len(frame) > 0 {
		n, err := conn.Write(frame)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrNoProgress
		}
		frame = frame[n:]
	}
	return nil
}

func (e *bindEntry) socket() (net.Conn, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, errClosed
	}
	return e.conn, nil
}

func bindServer(e *bindEntry, cfg serverBindConfig) (conn connection, err error) {
	defer func() {
		if err != nil {
			e.finish(err)
		}
	}()
	socket, err := e.socket()
	if err != nil {
		return connection{}, err
	}
	deadline, _ := e.ctx.Deadline()
	if err = e.internalIO("bind.deadline", func() error { return socket.SetDeadline(deadline) }); err != nil {
		return connection{}, err
	}
	var frame wire.Frame
	err = e.internalIO("bind.read", func() error {
		var readErr error
		frame, readErr = readBind(socket, wire.CommandBindRequest)
		return readErr
	})
	if err != nil {
		return connection{}, err
	}
	if frame.Header.Status != wire.StatusOK {
		return connection{}, errProtocol
	}
	version := version2
	if len(frame.Body) > 0 && frame.Body[len(frame.Body)-1] == 0 {
		version = version1
	}
	allowed := false
	for _, v := range cfg.versions {
		allowed = allowed || v == version
	}
	if !allowed {
		return connection{}, errProtocol
	}
	decode, encode := wire.DecodeBindRequestV2, wire.EncodeBindResponseV2
	if version == version1 {
		decode, encode = wire.DecodeBindRequest, wire.EncodeBindResponse
	}
	bind, err := decode(frame)
	if err != nil || bind.SystemID == "" {
		return connection{}, errProtocol
	}
	peer := bindInfo{SystemID: bind.SystemID, RemoteAddr: e.info.Peer.RemoteAddr, Version: version, BindType: bind.Type}
	if cfg.validateBind != nil {
		if err = cfg.validateBind(e.ctx, peer); err != nil {
			response, encodeErr := encode(frame.Header.Sequence, wire.StatusFailed, wire.Bind{Type: bind.Type})
			if encodeErr == nil {
				_ = e.internalIO("bind.write", func() error { return writeBind(socket, response) })
			}
			return connection{}, fmt.Errorf("%w: %w", errBindRejected, err)
		}
	}
	if err = e.reserve(peer, cfg.busyPeers[peer.SystemID]); err != nil {
		response, encodeErr := encode(frame.Header.Sequence, wire.StatusFailed, wire.Bind{Type: bind.Type})
		if encodeErr == nil {
			_ = e.internalIO("bind.write", func() error { return writeBind(socket, response) })
		}
		return connection{}, err
	}
	response, err := encode(frame.Header.Sequence, wire.StatusOK, wire.Bind{Type: bind.Type})
	if err != nil {
		return connection{}, err
	}
	if err = e.internalIO("bind.write", func() error { return writeBind(socket, response) }); err != nil {
		return connection{}, err
	}
	if err = e.internalIO("bind.deadline", func() error { return socket.SetDeadline(time.Time{}) }); err != nil {
		return connection{}, err
	}
	return e.publish()
}

func bindClient(e *bindEntry, cfg clientBindConfig) (conn connection, err error) {
	defer e.releaseProducer()
	defer func() {
		if err != nil {
			e.finish(err)
		}
	}()
	socket, err := e.socket()
	if err != nil {
		return connection{}, err
	}
	deadline, _ := e.ctx.Deadline()
	if err = e.internalIO("bind.deadline", func() error { return socket.SetDeadline(deadline) }); err != nil {
		return connection{}, err
	}
	encode, decode := wire.EncodeBindRequestV2, wire.DecodeBindResponseV2
	if cfg.version == version1 {
		encode, decode = wire.EncodeBindRequest, wire.DecodeBindResponse
	}
	request, err := encode(1, wire.Bind{Type: cfg.bindType, SystemID: cfg.systemID})
	if err != nil {
		return connection{}, err
	}
	if err = e.internalIO("bind.write", func() error { return writeBind(socket, request) }); err != nil {
		return connection{}, err
	}
	var response wire.Frame
	err = e.internalIO("bind.read", func() error {
		var readErr error
		response, readErr = readBind(socket, wire.CommandBindResponse)
		return readErr
	})
	if err != nil {
		return connection{}, err
	}
	if response.Header.Sequence != 1 {
		return connection{}, errProtocol
	}
	if response.Header.Status != wire.StatusOK {
		return connection{}, errBindRejected
	}
	bind, err := decode(response)
	if err != nil || bind.Type != cfg.bindType {
		return connection{}, errProtocol
	}
	if err = e.reserve(bindInfo{SystemID: bind.SystemID, Version: cfg.version, BindType: bind.Type}, cfg.busyAgreed); err != nil {
		return connection{}, err
	}
	if err = e.internalIO("bind.deadline", func() error { return socket.SetDeadline(time.Time{}) }); err != nil {
		return connection{}, err
	}
	return e.publish()
}

type connector struct {
	mu      sync.Mutex
	owner   *bindRegistry
	config  clientBindConfig
	trying  bool
	current connection
}

func (c *connector) connect(ctx context.Context) (connection, error) {
	return c.connectMode(ctx, false)
}

func (c *connector) connectMode(ctx context.Context, automatic bool) (connection, error) {
	c.mu.Lock()
	c.owner.mu.Lock()
	if !automatic && c.owner.messages != nil && c.owner.messages.reconnecting {
		c.owner.mu.Unlock()
		c.mu.Unlock()
		return connection{}, ErrReconnectInProgress
	}
	c.owner.mu.Unlock()
	if c.trying {
		c.mu.Unlock()
		return connection{}, errConnecting
	}
	if c.current.info().State == "bound" {
		c.mu.Unlock()
		return connection{}, errDuplicate
	}
	c.trying = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.trying = false
		c.mu.Unlock()
	}()
	c.owner.mu.Lock()
	if c.owner.stopped || c.owner.stopping {
		c.owner.mu.Unlock()
		return connection{}, errStopped
	}
	c.owner.dials++
	c.owner.signalLocked()
	c.owner.mu.Unlock()
	defer func() {
		c.owner.mu.Lock()
		c.owner.dials--
		c.owner.signalLocked()
		c.owner.mu.Unlock()
	}()
	if err := ctx.Err(); err != nil {
		return connection{}, err
	}
	attemptCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.owner.ctx, cancel)
	defer stop()
	defer cancel()
	dialCtx, dialCancel := context.WithTimeout(attemptCtx, c.config.connectTimeout)
	socket, err := c.config.dialContext(dialCtx, "tcp", c.config.address)
	dialErr := dialCtx.Err()
	dialCancel()
	if socket != nil && (err != nil || dialErr != nil) {
		_ = socket.Close()
	}
	if err != nil {
		return connection{}, err
	}
	if dialErr != nil {
		return connection{}, dialErr
	}
	if socket == nil {
		return connection{}, fmt.Errorf("%w: DialContext returned a nil connection without an error", errInvalidConfig)
	}
	e, err := c.owner.begin(attemptCtx, socket, c.config.bindTimeout)
	if err != nil {
		return connection{}, err
	}
	conn, err := bindClient(e, c.config)
	if err != nil {
		return connection{}, err
	}
	c.mu.Lock()
	c.current = conn
	c.mu.Unlock()
	return conn, nil
}

// runAccept hands published sockets to the transport engine, not to application callbacks.
func runAccept(r *bindRegistry, listener net.Listener, cfg serverBindConfig, bound func(connection)) error {
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		_ = listener.Close()
		return errStopped
	}
	r.acceptors++
	r.signalLocked()
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.acceptors--
		r.signalLocked()
		r.mu.Unlock()
	}()
	stopListener := context.AfterFunc(r.ctx, func() { _ = listener.Close() })
	defer stopListener()
	var retry time.Duration
	for {
		socket, err := r.acceptInternal(listener)
		if err != nil {
			if socket != nil {
				_ = socket.Close()
			}
			if r.ctx.Err() != nil {
				return nil
			}
			if temporary, ok := err.(net.Error); ok && temporary.Temporary() {
				if retry == 0 {
					retry = 5 * time.Millisecond
				} else if retry < time.Second {
					retry *= 2
					if retry > time.Second {
						retry = time.Second
					}
				}
				timer := time.NewTimer(retry)
				select {
				case <-timer.C:
				case <-r.ctx.Done():
					timer.Stop()
					return nil
				}
				continue
			}
			r.stop()
			_ = listener.Close()
			return err
		}
		if socket == nil {
			r.stop()
			_ = listener.Close()
			return fmt.Errorf("%w: Listener.Accept returned a nil connection without an error", errInvalidConfig)
		}
		retry = 0
		e, err := r.begin(r.ctx, socket, cfg.bindTimeout)
		if err != nil {
			if errors.Is(err, errStopped) {
				return nil
			}
			continue
		}
		go func() {
			defer e.releaseProducer()
			conn, err := bindServer(e, cfg)
			if err == nil {
				bound(conn)
			}
		}()
	}
}
