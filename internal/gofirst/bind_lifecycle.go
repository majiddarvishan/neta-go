package gofirst

import "time"

func newCallbackBindRegistry(limits bindLimits, workers WorkerConfig, onClose func(connectionInfo, error)) (*bindRegistry, error) {
	settings, err := normalizeSettings(SessionConfig{}, OwnerLimits{}, workers, ReconnectConfig{})
	if err != nil {
		return nil, err
	}
	r, err := newBindRegistry(limits, onClose != nil)
	if err != nil {
		return nil, err
	}
	r.closeHandler = onClose
	r.lifecycleLimit = settings.workers.Lifecycle
	r.lifecycleIdle = *settings.workers.IdleTimeout
	return r, nil
}

func (r *bindRegistry) startCloseWorkersLocked() {
	if r.closeHandler == nil {
		return
	}
	demand := r.lifecycleRunning + len(r.closeEvents)
	for r.lifecycleWorkers < r.lifecycleLimit && r.lifecycleWorkers < demand {
		r.lifecycleWorkers++
		go r.runCloseWorker()
	}
}

func (r *bindRegistry) runCloseWorker() {
	defer func() {
		r.mu.Lock()
		r.lifecycleWorkers--
		r.startCloseWorkersLocked()
		r.signalLocked()
		r.mu.Unlock()
	}()
	idleDeadline := time.Now().Add(r.lifecycleIdle)
	timer := time.NewTimer(r.lifecycleIdle)
	defer timer.Stop()
	for {
		r.mu.Lock()
		if len(r.closeEvents) != 0 {
			event := r.closeEvents[0]
			r.closeEvents[0] = nil
			r.closeEvents = r.closeEvents[1:]
			r.lifecycleRunning++
			r.mu.Unlock()
			r.deliverClose(event)
			idleDeadline = time.Now().Add(r.lifecycleIdle)
			continue
		}
		if r.stopped || !time.Now().Before(idleDeadline) {
			r.mu.Unlock()
			return
		}
		changed := r.changed
		r.mu.Unlock()
		timer.Reset(time.Until(idleDeadline))
		select {
		case <-changed:
		case <-timer.C:
		}
	}
}

func (r *bindRegistry) deliverClose(event *closeEvent) {
	defer func() {
		event.complete()
		r.mu.Lock()
		r.lifecycleRunning--
		r.signalLocked()
		r.mu.Unlock()
	}()
	r.closeHandler(event.info, event.cause)
}
