package gofirst

import "time"

func newConfiguredBindRegistry(limits bindLimits, settings runtimeSettings, onBound func(connection), onClose func(connectionInfo, error)) (*bindRegistry, error) {
	r, err := newBindRegistry(limits, onClose != nil)
	if err != nil {
		return nil, err
	}
	r.closeHandler = onClose
	r.lifecycleLimit = settings.workers.Lifecycle
	r.lifecycleIdle = *settings.workers.IdleTimeout
	r.boundHandler = onBound
	r.applicationLimit = settings.workers.Application
	r.applicationIdle = *settings.workers.IdleTimeout
	return r, nil
}

func (r *bindRegistry) startBoundWorkersLocked() {
	if r.boundHandler == nil && r.messages == nil {
		return
	}
	demand := r.applicationRunning + len(r.boundEvents)
	if r.messages != nil {
		demand += len(r.messages.readyApp)
	}
	for r.applicationWorkers < r.applicationLimit && r.applicationWorkers < demand {
		r.applicationWorkers++
		go r.runBoundWorker()
	}
	r.wakeApplicationLocked()
}

func (r *bindRegistry) wakeApplicationLocked() {
	if len(r.boundEvents) != 0 || r.messages != nil && len(r.messages.readyApp) != 0 {
		signalWake(r.applicationWake)
	}
}

func (r *bindRegistry) runBoundWorker() {
	defer func() {
		r.mu.Lock()
		r.applicationWorkers--
		r.startBoundWorkersLocked()
		r.signalLocked()
		r.mu.Unlock()
	}()
	idleDeadline := time.Now().Add(r.applicationIdle)
	timer := time.NewTimer(r.applicationIdle)
	defer timer.Stop()
	for {
		r.mu.Lock()
		if len(r.boundEvents) != 0 {
			entry := r.boundEvents[0]
			r.boundEvents[0] = nil
			r.boundEvents = r.boundEvents[1:]
			r.applicationRunning++
			r.wakeApplicationLocked()
			r.mu.Unlock()
			r.deliverBound(entry)
			idleDeadline = time.Now().Add(r.applicationIdle)
			continue
		}
		if r.messages != nil && len(r.messages.readyApp) != 0 {
			entry := r.messages.readyApp[0]
			r.messages.readyApp[0] = nil
			r.messages.readyApp = r.messages.readyApp[1:]
			entry.messages.appReady = false
			r.wakeApplicationLocked()
			r.mu.Unlock()
			r.runIncoming(entry)
			idleDeadline = time.Now().Add(r.applicationIdle)
			continue
		}
		if r.stopped || !time.Now().Before(idleDeadline) {
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		timer.Reset(time.Until(idleDeadline))
		select {
		case <-r.applicationWake:
		case <-r.workerStop:
		case <-timer.C:
		}
	}
}

func (r *bindRegistry) deliverBound(entry *bindEntry) {
	defer func() {
		entry.mu.Lock()
		r.mu.Lock()
		entry.boundPending = false
		if entry.producerDone {
			r.preBind--
		}
		r.applicationRunning--
		entry.readyApplicationLocked()
		r.signalLocked()
		r.mu.Unlock()
		entry.mu.Unlock()
	}()
	r.callbackCheckpoint("bound.begin")
	r.boundHandler(connection{entry.handle})
}
