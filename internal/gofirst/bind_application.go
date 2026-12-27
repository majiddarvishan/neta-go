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
	if r.boundHandler == nil {
		return
	}
	demand := r.applicationRunning + len(r.boundEvents)
	for r.applicationWorkers < r.applicationLimit && r.applicationWorkers < demand {
		r.applicationWorkers++
		go r.runBoundWorker()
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
			r.mu.Unlock()
			r.deliverBound(entry)
			idleDeadline = time.Now().Add(r.applicationIdle)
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

func (r *bindRegistry) deliverBound(entry *bindEntry) {
	defer func() {
		entry.mu.Lock()
		r.mu.Lock()
		entry.boundPending = false
		if entry.producerDone {
			r.preBind--
		}
		r.applicationRunning--
		r.signalLocked()
		r.mu.Unlock()
		entry.mu.Unlock()
	}()
	r.boundHandler(connection{entry.handle})
}
