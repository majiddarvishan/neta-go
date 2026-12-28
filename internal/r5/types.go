// Package r5 implements diagnostic D-078 load tooling, not library runtime policy.
package r5

import (
	"context"
	"time"
)

const PayloadSize = 1024

type Meta struct {
	Connection uint64
	Sequence   uint32
	Call       Stamp
}

type Reply struct {
	Meta
	Payload []byte
	Result  Result
	Entry   Stamp
}

// Sender must invoke done exactly once for an accepted Async call, and never
// for a direct error. Implementations must not retry or reroute requests.
type Sender interface {
	Async(context.Context, uint32, []byte, func(Reply)) (Meta, error)
	Sync(context.Context, uint32, []byte) (Reply, error)
}

type Hooks struct {
	Request   func(Meta, []byte, func([]byte) error)
	RequestAt func(Stamp, Meta, []byte, func([]byte) error)
	Now       func() Stamp
	Close     func(Meta, error)
}

type EndpointConfig struct {
	Implementation string
	Mode           string
	Address        string
	Sessions       int
	Hooks          Hooks
}

// Endpoint owns either one Server or Sessions independent Clients.
type Endpoint interface {
	Sender
	Address() string
	Ready(context.Context) error
	Snapshot() any
	Stop(context.Context) error
	WaitCallbacks(context.Context) error
}

type Config struct {
	RunID       string        `json:"run_id"`
	Sessions    int           `json:"sessions"`
	Rate        int           `json:"rate_per_second"`
	Duration    time.Duration `json:"duration_ns"`
	Warmup      time.Duration `json:"warmup_ns"`
	Drain       time.Duration `json:"drain_ns"`
	IdleBefore  time.Duration `json:"idle_before_ns"`
	IdleAfter   time.Duration `json:"idle_after_ns"`
	Mode        string        `json:"mode"`
	Workload    string        `json:"workload"`
	Direction   uint8         `json:"direction"`
	SyncWorkers int           `json:"sync_workers"`
	Queue       int           `json:"sync_queue"`
}
