package core

import "context"

// CurrentSession returns the current Bound Session generation. It returns
// (nil, false) while disconnected, connecting, unbinding or stopped.
func (c *Client) CurrentSession() (*Session, bool) {
	if c == nil {
		return nil, false
	}
	// State is lock-free, so one Client lock acquisition gives a consistent
	// "current and Bound" answer (REV-P05).
	c.mu.Lock()
	session := c.current
	current := !c.stopped && session != nil && session.State() == SessionStateBound
	c.mu.Unlock()
	if !current {
		return nil, false
	}
	return session, true
}

// boundSession resolves the current Bound Session for Client-level sends.
func (c *Client) boundSession() (*Session, error) {
	if c == nil {
		return nil, ErrClosed
	}
	if session, ok := c.CurrentSession(); ok {
		return session, nil
	}
	c.mu.Lock()
	stopped := c.stopped
	c.mu.Unlock()
	if stopped {
		return nil, ErrClosed
	}
	return nil, ErrNotBound
}

// SendRequest sends through the current Bound Session; see Session.SendRequest.
// It returns ErrNotBound while disconnected or reconnecting and ErrClosed
// after Stop. A Request is never retried on another Session generation.
func (c *Client) SendRequest(payload []byte, completion CompletionHandler) (uint32, error) {
	session, err := c.boundSession()
	if err != nil {
		return 0, err
	}
	return session.SendRequest(payload, completion)
}

// SendNoWait sends a one-way Request through the current Bound Session; see
// Session.SendNoWait and Client.SendRequest for the disconnected behavior.
func (c *Client) SendNoWait(payload []byte) (uint32, error) {
	session, err := c.boundSession()
	if err != nil {
		return 0, err
	}
	return session.SendNoWait(payload)
}

// Request sends payload through the current Bound Session and waits for the
// Response; see Session.Request and Client.SendRequest.
func (c *Client) Request(ctx context.Context, payload []byte) (Response, error) {
	session, err := c.boundSession()
	if err != nil {
		return Response{}, err
	}
	return session.Request(ctx, payload)
}

// Stop permanently stops the Client. It cancels an in-progress Connect and
// reconnect supervisor, Gracefully Unbinds the current Bound Session, and
// waits for internal Done publication rather than user callbacks.
func (c *Client) Stop(ctx context.Context) error {
	if c == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	c.mu.Lock()
	if c.stopDone != nil {
		done := c.stopDone
		c.mu.Unlock()
		select {
		case <-done:
			c.mu.Lock()
			err := c.stopErr
			c.mu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	c.stopDone = make(chan struct{})
	stopDone := c.stopDone
	c.stopped = true
	connectCancel := c.connectCancel
	connectDone := c.connectDone
	reconnectCancel := c.reconnectCancel
	reconnectDone := c.reconnectDone
	c.mu.Unlock()

	if connectCancel != nil {
		connectCancel()
	}
	if reconnectCancel != nil {
		reconnectCancel()
	}

	var stopErr error
	if connectDone != nil {
		select {
		case <-connectDone:
		case <-ctx.Done():
			stopErr = ctx.Err()
			// Connect owns the attempt goroutine. Its context has been cancelled;
			// wait for it to settle before observing the final current generation.
			<-connectDone
		}
	}
	if reconnectDone != nil {
		// The supervisor owns no user callbacks and its context has been
		// cancelled above. Wait until its timer/attempt loop has fully exited.
		<-reconnectDone
	}

	c.mu.Lock()
	session := c.current
	c.mu.Unlock()

	if session != nil {
		switch session.State() {
		case SessionStateBound, SessionStateUnbinding:
			if err := session.Unbind(ctx); err != nil && stopErr == nil {
				stopErr = err
			}
		default:
			session.Close()
		}

		select {
		case <-session.Done():
		case <-ctx.Done():
			stopErr = ctx.Err()
			session.Close()
			<-session.Done()
		}
	}

	if ctx.Err() != nil {
		stopErr = ctx.Err()
	}

	c.mu.Lock()
	if c.current == session {
		c.current = nil
	}
	c.stopErr = stopErr
	close(stopDone)
	c.mu.Unlock()
	return stopErr
}
