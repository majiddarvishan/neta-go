package common

import (
	"time"

	"github.com/majiddarvishan/goconfig"
	"github.com/majiddarvishan/neta-go"
)

func SessionSettings(n *goconfig.Node) (neta.SessionConfig, error) {
	settings := neta.SessionConfig{
		ApplicationConcurrency: Int(n, "application_concurrency", 0),
		CompletionConcurrency:  Int(n, "completion_concurrency", 0),
		Pending:                Int(n, "max_outstanding_requests", 0),
		InboundQueueFrames:     Int(n, "max_incoming_frames", 0),
		OutboundQueueFrames:    Int(n, "max_outgoing_frames", 0),
		InboundQueueBytes:      int64(Int(n, "max_queued_bytes", 0)),
		OutboundQueueBytes:     int64(Int(n, "max_queued_bytes", 0)),
	}
	timeout, err := Duration(n, "request_timeout", 0)
	if err != nil {
		return neta.SessionConfig{}, err
	}
	if Child(n, "request_timeout") != nil {
		settings.RequestTimeout = &timeout
	}
	return settings, nil
}

func Workers(n *goconfig.Node) neta.WorkerConfig {
	return neta.WorkerConfig{Application: Int(n, "application", 0), Completion: Int(n, "completion", 0), Lifecycle: Int(n, "lifecycle", 0)}
}

func Interval(n *goconfig.Node) (time.Duration, error) {
	return Duration(n, "stats_interval", 5*time.Second)
}
