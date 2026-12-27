package gofirst

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

var (
	errInvalidConfig = errors.New("neta: invalid configuration")
	errCapacity      = errors.New("neta: capacity exhausted")
	errDuplicate     = errors.New("neta: system ID already reserved")
	errClosed        = errors.New("neta: connection closed")
	errStopped       = errors.New("neta: owner stopped")
	errProtocol      = errors.New("neta: invalid protocol")
	errBindRejected  = errors.New("neta: bind rejected")
	errConnecting    = errors.New("neta: connection attempt in progress")
)

type protocolVersion uint8

const (
	version1 protocolVersion = 1
	version2 protocolVersion = 2
)

type bindInfo struct {
	SystemID   string
	RemoteAddr string
	Version    protocolVersion
	BindType   wire.BindType
}

type bindLimits struct {
	maxPreBind int
	maxBound   int
	closeSlots int
}

func normalizeBindLimits(limits bindLimits) (bindLimits, error) {
	for _, field := range []struct {
		name     string
		value    *int
		fallback int
	}{
		{"MaxPreBind", &limits.maxPreBind, 128},
		{"MaxBound", &limits.maxBound, 1024},
		{"OwnerLimits.CloseSlots", &limits.closeSlots, 1024},
	} {
		if *field.value < 0 {
			return bindLimits{}, fmt.Errorf("%w: %s must not be negative", errInvalidConfig, field.name)
		}
		if *field.value == 0 {
			*field.value = field.fallback
		}
	}
	return limits, nil
}

func bindDuration(value *time.Duration, field string) (time.Duration, error) {
	if value == nil {
		return 30 * time.Second, nil
	}
	if *value <= 0 {
		return 0, fmt.Errorf("%w: %s must be positive", errInvalidConfig, field)
	}
	return *value, nil
}

type serverBindConfig struct {
	versions     []protocolVersion
	busyPeers    map[string]bool
	validateBind func(context.Context, bindInfo) error
	bindTimeout  time.Duration
}

func newServerBindConfig(versions []protocolVersion, busyPeers map[string]bool, timeout *time.Duration, validate func(context.Context, bindInfo) error) (serverBindConfig, error) {
	cfg := serverBindConfig{versions: append([]protocolVersion(nil), versions...), validateBind: validate}
	if len(cfg.versions) == 0 {
		cfg.versions = []protocolVersion{version1, version2}
	}
	for _, v := range cfg.versions {
		if v != version1 && v != version2 {
			return serverBindConfig{}, fmt.Errorf("%w: Versions contains %d", errInvalidConfig, v)
		}
	}
	cfg.busyPeers = make(map[string]bool, len(busyPeers))
	for peer, agreed := range busyPeers {
		cfg.busyPeers[peer] = agreed
	}
	var err error
	cfg.bindTimeout, err = bindDuration(timeout, "BindTimeout")
	return cfg, err
}

type clientBindConfig struct {
	address        string
	systemID       string
	version        protocolVersion
	bindType       wire.BindType
	busyAgreed     bool
	connectTimeout time.Duration
	bindTimeout    time.Duration
	dialContext    func(context.Context, string, string) (net.Conn, error)
}

func newClientBindConfig(address, systemID string, version protocolVersion, direction wire.BindType, busy bool, connectTimeout, bindTimeout *time.Duration, dial func(context.Context, string, string) (net.Conn, error)) (clientBindConfig, error) {
	if version == 0 {
		version = version2
	}
	limit := 20
	if version == version1 {
		limit = 19
	}
	if version != version1 && version != version2 {
		return clientBindConfig{}, fmt.Errorf("%w: Version", errInvalidConfig)
	}
	if address == "" {
		return clientBindConfig{}, fmt.Errorf("%w: Address is required", errInvalidConfig)
	}
	if systemID == "" || len(systemID) > limit || strings.IndexByte(systemID, 0) >= 0 {
		return clientBindConfig{}, fmt.Errorf("%w: SystemID must contain 1..%d bytes without NUL", errInvalidConfig, limit)
	}
	if direction != wire.BindUniDirectional && direction != wire.BindBiDirectional {
		return clientBindConfig{}, fmt.Errorf("%w: BindType", errInvalidConfig)
	}
	connect, err := bindDuration(connectTimeout, "ConnectTimeout")
	if err != nil {
		return clientBindConfig{}, err
	}
	binding, err := bindDuration(bindTimeout, "BindTimeout")
	if err != nil {
		return clientBindConfig{}, err
	}
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	return clientBindConfig{address, systemID, version, direction, busy, connect, binding, dial}, nil
}
