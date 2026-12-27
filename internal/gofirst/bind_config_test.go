package gofirst

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func TestPhase2BindConfigCopiesMutableInputs(t *testing.T) {
	versions := []protocolVersion{version1, version2}
	peers := map[string]bool{"known": true}
	timeout := 2 * time.Second
	server, err := newServerBindConfig(versions, peers, &timeout, nil)
	if err != nil {
		t.Fatal(err)
	}
	client, err := newClientBindConfig("peer:1", "client", version2, wire.BindBiDirectional, false, &timeout, &timeout, nil)
	if err != nil {
		t.Fatal(err)
	}
	versions[0] = 9
	peers["known"] = false
	peers["unknown"] = true
	timeout = 0
	if server.versions[0] != version1 || !server.busyPeers["known"] || server.busyPeers["unknown"] || server.bindTimeout != 2*time.Second || client.bindTimeout != 2*time.Second || client.connectTimeout != 2*time.Second {
		t.Fatal("constructed configuration retained caller-owned mutable values")
	}
}

func TestPhase2BindConfigBoundaries(t *testing.T) {
	for _, version := range []protocolVersion{version1, version2} {
		for _, size := range []int{0, 19, 20, 21} {
			cfg, err := newClientBindConfig("peer:1", strings.Repeat("x", size), version, wire.BindBiDirectional, false, nil, nil, nil)
			valid := size > 0 && (size <= 19 || version == version2 && size == 20)
			if (err == nil) != valid || !valid && !errors.Is(err, errInvalidConfig) {
				t.Fatalf("V%d SystemID bytes=%d error=%v", version, size, err)
			}
			if valid && (cfg.version != version || cfg.connectTimeout != 30*time.Second || cfg.bindTimeout != 30*time.Second) {
				t.Fatal("unexpected effective configuration")
			}
		}
	}
	for _, id := range []string{"a\x00b", strings.Repeat("ب", 10) + "x"} {
		if _, err := newClientBindConfig("peer:1", id, version2, wire.BindBiDirectional, false, nil, nil, nil); !errors.Is(err, errInvalidConfig) {
			t.Fatalf("invalid encoded SystemID accepted: %q, %v", id, err)
		}
	}
	for _, value := range []time.Duration{0, -1, -time.Second} {
		if _, err := newServerBindConfig(nil, nil, &value, nil); !errors.Is(err, errInvalidConfig) {
			t.Fatalf("server timeout=%v accepted: %v", value, err)
		}
		for _, which := range []string{"connect", "bind"} {
			var connect, binding *time.Duration
			if which == "connect" {
				connect = &value
			} else {
				binding = &value
			}
			if _, err := newClientBindConfig("peer:1", "client", version2, wire.BindBiDirectional, false, connect, binding, nil); !errors.Is(err, errInvalidConfig) {
				t.Fatalf("client %s timeout=%v accepted: %v", which, value, err)
			}
		}
	}
	if _, err := newServerBindConfig([]protocolVersion{3}, nil, nil, nil); !errors.Is(err, errInvalidConfig) {
		t.Fatalf("invalid Server version accepted: %v", err)
	}
	if _, err := newClientBindConfig("peer:1", "client", 3, wire.BindBiDirectional, false, nil, nil, nil); !errors.Is(err, errInvalidConfig) {
		t.Fatalf("invalid Client version accepted: %v", err)
	}
	if _, err := newClientBindConfig("", "client", version2, wire.BindBiDirectional, false, nil, nil, nil); !errors.Is(err, errInvalidConfig) {
		t.Fatalf("empty address accepted: %v", err)
	}
	if _, err := newClientBindConfig("peer:1", "client", version2, 2, false, nil, nil, nil); !errors.Is(err, errInvalidConfig) {
		t.Fatalf("invalid Bind direction accepted: %v", err)
	}
}

func TestPhase2BindLimitDefaultsAndValidation(t *testing.T) {
	got, err := normalizeBindLimits(bindLimits{})
	if err != nil || got != (bindLimits{128, 1024, 1024}) {
		t.Fatalf("defaults=%+v error=%v", got, err)
	}
	for _, limits := range []bindLimits{{maxPreBind: -1}, {maxBound: -1}, {closeSlots: -1}} {
		if _, err := normalizeBindLimits(limits); !errors.Is(err, errInvalidConfig) {
			t.Fatalf("negative capacity accepted: %+v %v", limits, err)
		}
	}
}
