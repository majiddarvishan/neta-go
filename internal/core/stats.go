package core

// SessionStats is a point-in-time snapshot of one Session's queues. Fields are
// read under the Session lock, so they are mutually consistent.
type SessionStats struct {
	State                SessionState
	PendingRequests      int    // admitted Requests awaiting a Response or timeout
	QueuedOutboundFrames uint32 // Application frames waiting for the writer
	QueuedOutboundBytes  uint64
	QueuedInboundFrames  uint32 // inbound Application frames waiting for a callback worker
	QueuedInboundBytes   uint64
}

// WorkerPoolStats describes one owner-scoped callback worker pool.
type WorkerPoolStats struct {
	MaxWorkers      uint32
	Workers         uint32
	ActiveCallbacks uint32
	IdleWorkers     uint32
	QueuedCallbacks uint32
	CreatedWorkers  uint64
	RetiredWorkers  uint64
}

// OwnerStats is the resource and worker usage shared by every Session of one
// Client or Server. Queued Application counters are only tracked by a Server
// (its aggregate budget); they stay zero for a Client.
type OwnerStats struct {
	OutstandingRequests      uint32
	RetainedApplicationBytes uint64
	RetainedCompletionBytes  uint64
	QueuedApplicationBytes   uint64
	QueuedApplicationFrames  uint32
	OnCloseEventCredits      uint32

	ApplicationWorkers WorkerPoolStats
	CompletionWorkers  WorkerPoolStats
	OnCloseWorkers     WorkerPoolStats
}

// ClientStats is a snapshot of a Client.
type ClientStats struct {
	OwnerStats
	Bound      bool   // the current generation is Bound
	Generation uint64 // number of connection generations started so far
}

// ServerStats is a snapshot of a Server.
type ServerStats struct {
	OwnerStats
	BoundSessions   int
	PreBindSessions int

	// InboundFrameLimitRefusals counts valid Stream Request headers refused
	// at the per-Session incoming frame-count limit over the Server's lifetime.
	// It includes refusals with no busy reply and excludes other capacity limits.
	InboundFrameLimitRefusals uint64
}

// Stats returns a snapshot of the Session's queues. It never blocks on I/O.
func (s *Session) Stats() SessionStats {
	if s == nil {
		return SessionStats{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return SessionStats{
		State:                s.state,
		PendingRequests:      len(s.pending),
		QueuedOutboundFrames: s.queuedAppFrames,
		QueuedOutboundBytes:  s.queuedAppBytes,
		QueuedInboundFrames:  s.queuedIncomingFrames,
		QueuedInboundBytes:   s.queuedIncomingBytes,
	}
}

// Stats returns a snapshot of the Client's shared budgets and worker pools.
func (c *Client) Stats() ClientStats {
	if c == nil {
		return ClientStats{}
	}
	stats := ClientStats{OwnerStats: ownerStats(c.resources, c.callbacks)}
	c.mu.Lock()
	stats.Generation = c.generation
	current := c.current
	c.mu.Unlock()
	stats.Bound = current != nil && current.State() == SessionStateBound
	return stats
}

// Stats returns a snapshot of the Server's shared budgets, worker pools and
// Session counts.
func (s *Server) Stats() ServerStats {
	if s == nil {
		return ServerStats{}
	}
	stats := ServerStats{OwnerStats: ownerStats(s.resources, s.callbacks)}

	//NOTE: Read the lifetime total separately so brief bursts and closed sessions still count.
	if s.resources != nil {
		stats.InboundFrameLimitRefusals = s.resources.inboundFrameLimitRefusals.Load()
	}

	s.mu.Lock()
	stats.BoundSessions = len(s.boundIDs)
	stats.PreBindSessions = len(s.preBind)
	s.mu.Unlock()
	return stats
}

func ownerStats(resources *ownerResourceLedger, callbacks *ownerCallbackDispatcher) OwnerStats {
	used := resources.snapshot()
	stats := OwnerStats{
		OutstandingRequests:      used.outstandingRequests,
		RetainedApplicationBytes: used.retainedApplicationBytes,
		RetainedCompletionBytes:  used.retainedCompletionBytes,
		QueuedApplicationBytes:   used.queuedApplicationBytes,
		QueuedApplicationFrames:  used.queuedApplicationFrames,
		OnCloseEventCredits:      used.onCloseEventCredits,
	}
	if callbacks != nil {
		stats.ApplicationWorkers = poolStats(callbacks.application)
		stats.CompletionWorkers = poolStats(callbacks.completion)
		stats.OnCloseWorkers = poolStats(callbacks.onClose)
	}
	return stats
}

func poolStats(pool *callbackWorkerPool) WorkerPoolStats {
	if pool == nil {
		return WorkerPoolStats{}
	}
	snapshot := pool.snapshot()
	return WorkerPoolStats{
		MaxWorkers:      pool.maxWorkers,
		Workers:         snapshot.Workers,
		ActiveCallbacks: snapshot.ActiveCallbacks,
		IdleWorkers:     snapshot.IdleWorkers,
		QueuedCallbacks: snapshot.QueuedCallbacks,
		CreatedWorkers:  snapshot.CreatedWorkers,
		RetiredWorkers:  snapshot.RetiredWorkers,
	}
}
