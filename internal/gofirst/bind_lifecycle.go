package gofirst

import "time"

func newCallbackBindRegistry(limits bindLimits, workers WorkerConfig, onClose func(connectionInfo, error)) (*bindRegistry, error) {
	settings, err := normalizeSettings(SessionConfig{}, OwnerLimits{}, workers, ReconnectConfig{})
	if err != nil {
		return nil, err
	}
	return newConfiguredBindRegistry(limits, settings, nil, onClose)
}

func (r *bindRegistry) startCloseWorkersLocked() {
	demand := r.lifecycleRunning + len(r.closeEvents) + len(r.internalEvents)
	for r.lifecycleWorkers < r.lifecycleLimit && r.lifecycleWorkers < demand {
		r.lifecycleWorkers++
		go r.runCloseWorker()
	}
	r.wakeLifecycleLocked()
}

func (r *bindRegistry) wakeLifecycleLocked() {
	if len(r.closeEvents) != 0 || len(r.internalEvents) != 0 {
		signalWake(r.lifecycleWake)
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
		if len(r.internalEvents) != 0 && (r.internalTurn || len(r.closeEvents) == 0) {
			event := r.internalEvents[0]
			r.internalEvents[0] = nil
			r.internalEvents = r.internalEvents[1:]
			r.fillInternalLocked()
			r.internalTurn = false
			r.lifecycleRunning++
			r.wakeLifecycleLocked()
			r.signalLocked()
			r.mu.Unlock()
			r.deliverInternal(event)
			idleDeadline = time.Now().Add(r.lifecycleIdle)
			continue
		}
		if len(r.closeEvents) != 0 {
			r.internalTurn = true
			event := r.closeEvents[0]
			r.closeEvents[0] = nil
			r.closeEvents = r.closeEvents[1:]
			r.lifecycleRunning++
			r.wakeLifecycleLocked()
			r.mu.Unlock()
			r.deliverClose(event)
			idleDeadline = time.Now().Add(r.lifecycleIdle)
			continue
		}
		if r.stopped || !time.Now().Before(idleDeadline) {
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		timer.Reset(time.Until(idleDeadline))
		select {
		case <-r.lifecycleWake:
		case <-r.workerStop:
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
	r.callbackCheckpoint("close.begin")
	r.closeHandler(event.info, event.cause)
}
