package gofirst

import (
	"fmt"
	"runtime"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

type SessionConfig struct {
	RequestTimeout, WriteTimeout, FrameAssemblyTimeout *time.Duration
	EnquireIdle, EnquireTimeout, UnbindTimeout         *time.Duration
	InboundQueueFrames, OutboundQueueFrames            int
	InboundQueueBytes, OutboundQueueBytes              int64
	Pending, AsyncSlots, BusySlots, BusyBurst          int
	ResponseBytes, ApplicationBytes, ControlBytes      int64
	ApplicationConcurrency, CompletionConcurrency      int
}

type OwnerLimits struct {
	InboundQueueFrames, OutboundQueueFrames       int
	InboundQueueBytes, OutboundQueueBytes         int64
	Pending, AsyncSlots, BusySlots, CloseSlots    int
	ResponseBytes, ApplicationBytes, ControlBytes int64
}

type WorkerConfig struct {
	Application, Completion, Lifecycle int
	IdleTimeout                        *time.Duration
}

type ReconnectConfig struct {
	Enabled                bool
	InitialDelay, MaxDelay *time.Duration
}

type runtimeSettings struct {
	session   SessionConfig
	owner     OwnerLimits
	workers   WorkerConfig
	reconnect ReconnectConfig
}

func normalizeSettings(session SessionConfig, owner OwnerLimits, workers WorkerConfig, reconnect ReconnectConfig) (runtimeSettings, error) {
	settings := runtimeSettings{session, owner, workers, reconnect}
	processors := runtime.GOMAXPROCS(0)
	s, o, w, r := &settings.session, &settings.owner, &settings.workers, &settings.reconnect
	for _, field := range []struct {
		name     string
		value    *int
		fallback int
	}{
		{"Session.InboundQueueFrames", &s.InboundQueueFrames, 256},
		{"Session.OutboundQueueFrames", &s.OutboundQueueFrames, 256},
		{"Session.Pending", &s.Pending, 512},
		{"Session.AsyncSlots", &s.AsyncSlots, 512},
		{"Session.BusySlots", &s.BusySlots, 64},
		{"Session.BusyBurst", &s.BusyBurst, 4},
		{"Session.ApplicationConcurrency", &s.ApplicationConcurrency, 1},
		{"Session.CompletionConcurrency", &s.CompletionConcurrency, 1},
		{"OwnerLimits.InboundQueueFrames", &o.InboundQueueFrames, 65536},
		{"OwnerLimits.OutboundQueueFrames", &o.OutboundQueueFrames, 65536},
		{"OwnerLimits.Pending", &o.Pending, 32768},
		{"OwnerLimits.AsyncSlots", &o.AsyncSlots, 32768},
		{"OwnerLimits.BusySlots", &o.BusySlots, 4096},
		{"OwnerLimits.CloseSlots", &o.CloseSlots, 1024},
		{"Workers.Application", &w.Application, 2 * processors},
		{"Workers.Completion", &w.Completion, processors},
		{"Workers.Lifecycle", &w.Lifecycle, 2},
	} {
		if *field.value < 0 {
			return runtimeSettings{}, fmt.Errorf("%w: %s must not be negative", errInvalidConfig, field.name)
		}
		if *field.value == 0 {
			*field.value = field.fallback
		}
	}
	for _, field := range []struct {
		name     string
		value    *int64
		fallback int64
	}{
		{"Session.InboundQueueBytes", &s.InboundQueueBytes, 4 << 20},
		{"Session.OutboundQueueBytes", &s.OutboundQueueBytes, 4 << 20},
		{"Session.ResponseBytes", &s.ResponseBytes, 64 << 20},
		{"Session.ApplicationBytes", &s.ApplicationBytes, 16 << 20},
		{"Session.ControlBytes", &s.ControlBytes, 4 << 10},
		{"OwnerLimits.InboundQueueBytes", &o.InboundQueueBytes, 256 << 20},
		{"OwnerLimits.OutboundQueueBytes", &o.OutboundQueueBytes, 256 << 20},
		{"OwnerLimits.ResponseBytes", &o.ResponseBytes, 512 << 20},
		{"OwnerLimits.ApplicationBytes", &o.ApplicationBytes, 512 << 20},
		{"OwnerLimits.ControlBytes", &o.ControlBytes, 4 << 20},
	} {
		if *field.value < 0 {
			return runtimeSettings{}, fmt.Errorf("%w: %s must not be negative", errInvalidConfig, field.name)
		}
		if *field.value == 0 {
			*field.value = field.fallback
		}
	}
	for _, field := range []struct {
		name      string
		value     **time.Duration
		fallback  time.Duration
		allowZero bool
	}{
		{"Session.RequestTimeout", &s.RequestTimeout, 30 * time.Second, false},
		{"Session.WriteTimeout", &s.WriteTimeout, 30 * time.Second, false},
		{"Session.FrameAssemblyTimeout", &s.FrameAssemblyTimeout, 30 * time.Second, false},
		{"Session.EnquireIdle", &s.EnquireIdle, 30 * time.Second, true},
		{"Session.EnquireTimeout", &s.EnquireTimeout, 10 * time.Second, false},
		{"Session.UnbindTimeout", &s.UnbindTimeout, 10 * time.Second, false},
		{"Workers.IdleTimeout", &w.IdleTimeout, 30 * time.Second, false},
		{"Reconnect.InitialDelay", &r.InitialDelay, time.Second, false},
		{"Reconnect.MaxDelay", &r.MaxDelay, 30 * time.Second, false},
	} {
		value := field.fallback
		if *field.value != nil {
			value = **field.value
		}
		if value < 0 || value == 0 && !field.allowZero {
			return runtimeSettings{}, fmt.Errorf("%w: %s must be positive (only Session.EnquireIdle may be zero)", errInvalidConfig, field.name)
		}
		*field.value = &value
	}
	if s.InboundQueueBytes < wire.MaxFrameSize {
		return runtimeSettings{}, fmt.Errorf("%w: Session.InboundQueueBytes must be at least %d", errInvalidConfig, wire.MaxFrameSize)
	}
	if o.InboundQueueBytes < wire.MaxFrameSize {
		return runtimeSettings{}, fmt.Errorf("%w: OwnerLimits.InboundQueueBytes must be at least %d", errInvalidConfig, wire.MaxFrameSize)
	}
	if o.InboundQueueBytes < s.InboundQueueBytes {
		return runtimeSettings{}, fmt.Errorf("%w: OwnerLimits.InboundQueueBytes must be at least Session.InboundQueueBytes", errInvalidConfig)
	}
	if *r.InitialDelay > *r.MaxDelay {
		return runtimeSettings{}, fmt.Errorf("%w: Reconnect.InitialDelay must not exceed Reconnect.MaxDelay", errInvalidConfig)
	}
	return settings, nil
}
