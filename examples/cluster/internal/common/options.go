package common

import (
	"time"

	"github.com/majiddarvishan/goconfig"
	"github.com/majiddarvishan/neta-go"
)

// SessionOptions turns the "session" config section into neta Session
// options. Zero/missing values keep the library defaults.
func SessionOptions(n *goconfig.Node) ([]neta.SessionOption, error) {
	var out []neta.SessionOption
	if v := Int(n, "application_concurrency", 0); v > 0 {
		out = append(out, neta.WithApplicationCallbackConcurrency(uint32(v)))
	}
	if v := Int(n, "completion_concurrency", 0); v > 0 {
		out = append(out, neta.WithCompletionCallbackConcurrency(uint32(v)))
	}
	if v := Int(n, "max_outstanding_requests", 0); v > 0 {
		out = append(out, neta.WithMaxOutstandingRequestsPerSession(uint32(v)))
	}
	if v := Int(n, "max_incoming_frames", 0); v > 0 {
		out = append(out, neta.WithMaxIncomingApplicationFrames(uint32(v)))
	}
	if v := Int(n, "max_outgoing_frames", 0); v > 0 {
		out = append(out, neta.WithMaxOutgoingApplicationFrames(uint32(v)))
	}
	if v := Int(n, "max_queued_bytes", 0); v > 0 {
		out = append(out, neta.WithMaxQueuedIncomingBytes(uint64(v)), neta.WithMaxQueuedOutgoingBytes(uint64(v)))
	}
	timeout, err := Duration(n, "request_timeout", 0)
	if err != nil {
		return nil, err
	}
	if timeout > 0 {
		out = append(out, neta.WithRequestTimeout(timeout))
	}
	return out, nil
}

// Workers reads the "workers" section; 0 keeps the library default.
func Workers(n *goconfig.Node) neta.WorkerLimits {
	return neta.WorkerLimits{
		Application: uint32(Int(n, "application", 0)),
		Completion:  uint32(Int(n, "completion", 0)),
	}
}

// Interval reads "stats_interval" (default 5s).
func Interval(n *goconfig.Node) (time.Duration, error) {
	return Duration(n, "stats_interval", 5*time.Second)
}
