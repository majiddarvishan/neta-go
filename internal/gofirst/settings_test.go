package gofirst

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func phase2Duration(d time.Duration) *time.Duration { return &d }

func TestPhase2SettingsDefaults(t *testing.T) {
	cfg, err := normalizeSettings(SessionConfig{}, OwnerLimits{}, WorkerConfig{}, ReconnectConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.session.InboundQueueFrames != 256 || cfg.session.OutboundQueueFrames != 256 ||
		cfg.session.InboundQueueBytes != 4<<20 || cfg.session.OutboundQueueBytes != 4<<20 ||
		cfg.session.Pending != 512 || cfg.session.AsyncSlots != 512 || cfg.session.BusySlots != 64 || cfg.session.BusyBurst != 4 ||
		cfg.session.ResponseBytes != 64<<20 || cfg.session.ApplicationBytes != 16<<20 || cfg.session.ControlBytes != 4<<10 ||
		cfg.session.ApplicationConcurrency != 1 || cfg.session.CompletionConcurrency != 1 {
		t.Fatalf("session defaults=%+v", cfg.session)
	}
	if cfg.owner != (OwnerLimits{65536, 65536, 256 << 20, 256 << 20, 32768, 32768, 4096, 1024, 512 << 20, 512 << 20, 4 << 20}) {
		t.Fatalf("owner defaults=%+v", cfg.owner)
	}
	for _, d := range []*time.Duration{cfg.session.RequestTimeout, cfg.session.WriteTimeout, cfg.session.FrameAssemblyTimeout, cfg.session.EnquireIdle, cfg.workers.IdleTimeout} {
		if *d != 30*time.Second {
			t.Fatalf("duration default=%v", *d)
		}
	}
	if *cfg.session.EnquireTimeout != 10*time.Second || *cfg.session.UnbindTimeout != 10*time.Second ||
		*cfg.reconnect.InitialDelay != time.Second || *cfg.reconnect.MaxDelay != 30*time.Second || cfg.reconnect.Enabled {
		t.Fatal("unexpected timeout or Reconnect defaults")
	}
	if cfg.workers.Application != 2*runtime.GOMAXPROCS(0) || cfg.workers.Completion != runtime.GOMAXPROCS(0) || cfg.workers.Lifecycle != 2 {
		t.Fatalf("worker defaults=%+v", cfg.workers)
	}
}

func TestPhase2InboundByteMinimumsAndRelation(t *testing.T) {
	for _, tc := range []struct {
		session int64
		owner   int64
		field   string
	}{
		{1<<20 - 1, 1 << 20, "Session.InboundQueueBytes"},
		{1 << 20, 1<<20 - 1, "OwnerLimits.InboundQueueBytes"},
		{1 << 20, 1 << 20, ""},
		{8 << 20, 4 << 20, "OwnerLimits.InboundQueueBytes"},
		{8 << 20, 8<<20 - 1, "OwnerLimits.InboundQueueBytes"},
		{8 << 20, 8 << 20, ""},
		{8 << 20, 8<<20 + 1, ""},
		{512 << 20, 0, "OwnerLimits.InboundQueueBytes"},
	} {
		t.Run(fmt.Sprintf("%d/%d", tc.session, tc.owner), func(t *testing.T) {
			cfg, err := normalizeSettings(SessionConfig{InboundQueueBytes: tc.session}, OwnerLimits{InboundQueueBytes: tc.owner}, WorkerConfig{}, ReconnectConfig{})
			if tc.field == "" {
				if err != nil || cfg.session.InboundQueueBytes != tc.session || cfg.owner.InboundQueueBytes != tc.owner {
					t.Fatalf("valid byte limits rejected or changed: %v", err)
				}
			} else if !errors.Is(err, errInvalidConfig) || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("error=%v, expected %s", err, tc.field)
			}
		})
	}
	if _, err := normalizeSettings(SessionConfig{Pending: 10, OutboundQueueBytes: 100}, OwnerLimits{Pending: 1, OutboundQueueBytes: 1}, WorkerConfig{}, ReconnectConfig{}); err != nil {
		t.Fatalf("invented cross-level constraint outside inbound bytes: %v", err)
	}
}

func TestPhase2EveryNegativeCapacityNamesField(t *testing.T) {
	for _, group := range []string{"Session", "OwnerLimits", "Workers"} {
		var sample any
		switch group {
		case "Session":
			sample = SessionConfig{}
		case "OwnerLimits":
			sample = OwnerLimits{}
		case "Workers":
			sample = WorkerConfig{}
		}
		typ := reflect.TypeOf(sample)
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			if field.Type.Kind() != reflect.Int && field.Type.Kind() != reflect.Int64 {
				continue
			}
			t.Run(group+"."+field.Name, func(t *testing.T) {
				var session SessionConfig
				var owner OwnerLimits
				var workers WorkerConfig
				values := map[string]any{"Session": &session, "OwnerLimits": &owner, "Workers": &workers}
				reflect.ValueOf(values[group]).Elem().Field(i).SetInt(-1)
				_, err := normalizeSettings(session, owner, workers, ReconnectConfig{})
				if !errors.Is(err, errInvalidConfig) || !strings.Contains(err.Error(), group+"."+field.Name) {
					t.Fatalf("negative capacity error=%v", err)
				}
			})
		}
	}
}

func TestPhase2EveryExplicitDurationIsValidatedAndCopied(t *testing.T) {
	for _, group := range []string{"Session", "Workers", "Reconnect"} {
		var sample any
		switch group {
		case "Session":
			sample = SessionConfig{}
		case "Workers":
			sample = WorkerConfig{}
		case "Reconnect":
			sample = ReconnectConfig{}
		}
		typ := reflect.TypeOf(sample)
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			if field.Type != reflect.TypeOf((*time.Duration)(nil)) {
				continue
			}
			t.Run(group+"."+field.Name, func(t *testing.T) {
				for _, d := range []time.Duration{0, -1, -time.Second} {
					var session SessionConfig
					var workers WorkerConfig
					var reconnect ReconnectConfig
					values := map[string]any{"Session": &session, "Workers": &workers, "Reconnect": &reconnect}
					reflect.ValueOf(values[group]).Elem().Field(i).Set(reflect.ValueOf(&d))
					cfg, err := normalizeSettings(session, OwnerLimits{}, workers, reconnect)
					if group == "Session" && field.Name == "EnquireIdle" && d == 0 {
						if err != nil || *cfg.session.EnquireIdle != 0 {
							t.Fatal("explicit zero did not disable outgoing probes")
						}
					} else if !errors.Is(err, errInvalidConfig) || !strings.Contains(err.Error(), group+"."+field.Name) {
						t.Fatalf("explicit duration %v error=%v", d, err)
					}
				}
				value := 2 * time.Second
				var session SessionConfig
				var workers WorkerConfig
				var reconnect ReconnectConfig
				values := map[string]any{"Session": &session, "Workers": &workers, "Reconnect": &reconnect}
				reflect.ValueOf(values[group]).Elem().Field(i).Set(reflect.ValueOf(&value))
				cfg, err := normalizeSettings(session, OwnerLimits{}, workers, reconnect)
				if err != nil {
					t.Fatal(err)
				}
				value = 0
				copies := map[string]any{"Session": cfg.session, "Workers": cfg.workers, "Reconnect": cfg.reconnect}
				copied := reflect.ValueOf(copies[group]).Field(i).Interface().(*time.Duration)
				if *copied != 2*time.Second || copied == &value {
					t.Fatal("duration was not independently copied")
				}
			})
		}
	}
}

func TestPhase2ReconnectValidationIndependentOfEnabled(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, tc := range []struct {
			initial, max *time.Duration
			valid        bool
		}{
			{nil, nil, true},
			{phase2Duration(2 * time.Second), phase2Duration(time.Second), false},
			{nil, phase2Duration(500 * time.Millisecond), false},
			{phase2Duration(31 * time.Second), nil, false},
			{phase2Duration(500 * time.Millisecond), phase2Duration(500 * time.Millisecond), true},
			{phase2Duration(250 * time.Millisecond), phase2Duration(500 * time.Millisecond), true},
			{phase2Duration(0), phase2Duration(10 * time.Second), false},
			{phase2Duration(2 * time.Second), phase2Duration(0), false},
			{phase2Duration(-1), nil, false},
			{nil, phase2Duration(-time.Second), false},
		} {
			cfg, err := normalizeSettings(SessionConfig{}, OwnerLimits{}, WorkerConfig{}, ReconnectConfig{enabled, tc.initial, tc.max})
			if (err == nil) != tc.valid || err != nil && !errors.Is(err, errInvalidConfig) {
				t.Fatalf("Reconnect enabled=%v valid=%v error=%v", enabled, tc.valid, err)
			}
			if tc.valid && cfg.reconnect.Enabled != enabled {
				t.Fatal("duration settings changed Reconnect enablement")
			}
		}
	}
}
