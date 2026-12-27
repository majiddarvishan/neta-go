// Command server-config maps strict JSON and CLI overrides to ServerConfig.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"time"

	neta "github.com/majiddarvishan/neta-go"
)

type serverConfig struct {
	ListenAddress        *string `json:"listen_address"`
	ProtocolVersion      *string `json:"protocol_version"`
	PreBindTimeout       *string `json:"pre_bind_handshake_timeout"`
	FrameTimeout         *string `json:"frame_assembly_timeout"`
	WriteTimeout         *string `json:"write_timeout"`
	MaxBoundSessions     *uint32 `json:"max_bound_sessions"`
	MaxPendingPreBind    *uint32 `json:"max_pending_pre_bind_sessions"`
	ApplicationWorkers   *uint32 `json:"application_workers"`
	CompletionWorkers    *uint32 `json:"completion_workers"`
	OnCloseWorkers       *uint32 `json:"on_close_workers"`
	OnCloseCredits       *uint32 `json:"on_close_event_credits"`
	AggregateQueueBytes  *uint64 `json:"aggregate_queued_application_bytes"`
	AggregateQueueFrames *uint32 `json:"aggregate_queued_application_frames"`
	AppConcurrency       *uint32 `json:"application_callback_concurrency"`
	MaxIncomingFrames    *uint32 `json:"max_incoming_application_frames"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func readServerJSON(path string) (serverConfig, error) {
	file, err := os.Open(path)
	if err != nil {
		return serverConfig{}, fmt.Errorf("open -config: %w", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var config serverConfig
	if err := decoder.Decode(&config); err != nil {
		return serverConfig{}, fmt.Errorf("decode -config: %w", err)
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return serverConfig{}, fmt.Errorf("-config must contain exactly one JSON object")
		}
		return serverConfig{}, fmt.Errorf("trailing -config data: %w", err)
	}
	return config, nil
}

func parseServerArgs(args []string) (serverConfig, error) {
	fs := flag.NewFlagSet("server-config", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configFile := fs.String("config", "", "optional strict JSON config file")
	listen := fs.String("listen", "", "Server TCP address (use 127.0.0.1:0 for an ephemeral port)")
	protocol := fs.String("protocol", "", "v1 or v2 (default v2, accepts both)")
	preBind := fs.String("pre-bind-timeout", "", "e.g. 10s")
	frame := fs.String("frame-timeout", "", "e.g. 10s")
	write := fs.String("write-timeout", "", "e.g. 10s")
	maxBound := fs.Uint("max-bound", 0, "maximum Bound sessions")
	maxPending := fs.Uint("max-pending-prebind", 0, "maximum pending Bind sessions")
	appWorkers := fs.Uint("app-workers", 0, "Server-wide Application workers")
	completionWorkers := fs.Uint("completion-workers", 0, "Server-wide Completion workers")
	onCloseWorkers := fs.Uint("onclose-workers", 0, "Server-wide OnClose workers")
	onCloseCredits := fs.Uint("onclose-credits", 0, "Server-wide pre-admission OnClose credits")
	queueBytes := fs.Uint64("queue-bytes", 0, "Server-wide queued Application budget in bytes")
	queueFrames := fs.Uint("queue-frames", 0, "Server-wide queued Application frame count")
	appConcurrency := fs.Uint("app-concurrency", 0, "per-Session Application callback concurrency")
	maxIncoming := fs.Uint("max-incoming", 0, "per-Session incoming Application frames")
	if err := fs.Parse(args); err != nil {
		return serverConfig{}, err
	}
	if fs.NArg() > 0 {
		return serverConfig{}, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}
	var cfg serverConfig
	var err error
	if *configFile != "" {
		cfg, err = readServerJSON(*configFile)
		if err != nil {
			return serverConfig{}, err
		}
	}
	var overflow error
	uint32Value := func(name string, value uint) *uint32 {
		if value > uint(^uint32(0)) {
			overflow = fmt.Errorf("%s overflows uint32", name)
			return nil
		}
		v := uint32(value)
		return &v
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "listen":
			cfg.ListenAddress = listen
		case "protocol":
			cfg.ProtocolVersion = protocol
		case "pre-bind-timeout":
			cfg.PreBindTimeout = preBind
		case "frame-timeout":
			cfg.FrameTimeout = frame
		case "write-timeout":
			cfg.WriteTimeout = write
		case "max-bound":
			cfg.MaxBoundSessions = uint32Value(f.Name, *maxBound)
		case "max-pending-prebind":
			cfg.MaxPendingPreBind = uint32Value(f.Name, *maxPending)
		case "app-workers":
			cfg.ApplicationWorkers = uint32Value(f.Name, *appWorkers)
		case "completion-workers":
			cfg.CompletionWorkers = uint32Value(f.Name, *completionWorkers)
		case "onclose-workers":
			cfg.OnCloseWorkers = uint32Value(f.Name, *onCloseWorkers)
		case "onclose-credits":
			cfg.OnCloseCredits = uint32Value(f.Name, *onCloseCredits)
		case "queue-bytes":
			cfg.AggregateQueueBytes = queueBytes
		case "queue-frames":
			cfg.AggregateQueueFrames = uint32Value(f.Name, *queueFrames)
		case "app-concurrency":
			cfg.AppConcurrency = uint32Value(f.Name, *appConcurrency)
		case "max-incoming":
			cfg.MaxIncomingFrames = uint32Value(f.Name, *maxIncoming)
		}
	})
	if overflow != nil {
		return serverConfig{}, overflow
	}
	return cfg, nil
}

func serverSettings(cfg serverConfig) (neta.ServerConfig, error) {
	settings := neta.ServerConfig{ListenAddress: "127.0.0.1:2775", Handlers: neta.Handlers{OnRequest: func(req neta.IncomingRequest) {
		_ = req.Reply(append([]byte("echo: "), req.Payload...), neta.StatusOK)
	}}}
	if cfg.ListenAddress != nil {
		settings.ListenAddress = *cfg.ListenAddress
	}
	if cfg.ProtocolVersion != nil {
		switch strings.ToLower(*cfg.ProtocolVersion) {
		case "v1":
			settings.Versions = []neta.ProtocolVersion{neta.ProtocolV1}
		case "v2":
			settings.Versions = nil
		default:
			return neta.ServerConfig{}, fmt.Errorf("protocol_version: expected v1/v2, got %q", *cfg.ProtocolVersion)
		}
	}
	for _, field := range []struct {
		name   string
		raw    *string
		target **time.Duration
	}{
		{"pre_bind_handshake_timeout", cfg.PreBindTimeout, &settings.BindTimeout},
		{"frame_assembly_timeout", cfg.FrameTimeout, &settings.Session.FrameAssemblyTimeout},
		{"write_timeout", cfg.WriteTimeout, &settings.Session.WriteTimeout},
	} {
		if field.raw != nil {
			d, err := time.ParseDuration(*field.raw)
			if err != nil {
				return neta.ServerConfig{}, fmt.Errorf("%s %q: %w", field.name, *field.raw, err)
			}
			*field.target = &d
		}
	}
	for _, field := range []struct {
		name   string
		value  *uint32
		target *int
	}{
		{"max_bound_sessions", cfg.MaxBoundSessions, &settings.MaxBound},
		{"max_pending_pre_bind_sessions", cfg.MaxPendingPreBind, &settings.MaxPreBind},
		{"application_workers", cfg.ApplicationWorkers, &settings.Workers.Application},
		{"completion_workers", cfg.CompletionWorkers, &settings.Workers.Completion},
		{"on_close_workers", cfg.OnCloseWorkers, &settings.Workers.Lifecycle},
		{"on_close_event_credits", cfg.OnCloseCredits, &settings.OwnerLimits.CloseSlots},
		{"aggregate_queued_application_frames", cfg.AggregateQueueFrames, &settings.OwnerLimits.OutboundQueueFrames},
		{"application_callback_concurrency", cfg.AppConcurrency, &settings.Session.ApplicationConcurrency},
		{"max_incoming_application_frames", cfg.MaxIncomingFrames, &settings.Session.InboundQueueFrames},
	} {
		if field.value != nil {
			if *field.value == 0 {
				return neta.ServerConfig{}, fmt.Errorf("%s must be positive when explicitly supplied", field.name)
			}
			*field.target = int(*field.value)
		}
	}
	if settings.Session.ApplicationConcurrency > 32 {
		return neta.ServerConfig{}, fmt.Errorf("this example limits application_callback_concurrency to 32")
	}
	if cfg.AggregateQueueBytes != nil {
		if *cfg.AggregateQueueBytes == 0 || *cfg.AggregateQueueBytes > uint64(^uint64(0)>>1) {
			return neta.ServerConfig{}, fmt.Errorf("aggregate_queued_application_bytes must be a positive int64")
		}
		settings.OwnerLimits.OutboundQueueBytes = int64(*cfg.AggregateQueueBytes)
	}
	return settings, nil
}

func run(ctx context.Context, args []string) error {
	cfg, err := parseServerArgs(args)
	if err != nil {
		return err
	}
	settings, err := serverSettings(cfg)
	if err != nil {
		return err
	}
	settings.Handlers = neta.Handlers{
		OnBound: func(conn neta.Connection) {
			log.Printf("connection bound: system_id=%q protocol_version=%d", conn.Info().Peer.SystemID, conn.Info().Peer.Version)
		},
		OnRequest: func(r neta.IncomingRequest) {
			if bytes.HasPrefix(r.Payload, []byte("event:")) {
				log.Printf("one-way event sequence=%d", r.Sequence)
				return
			}
			if err := r.Reply(append([]byte("echo: "), r.Payload...), neta.StatusOK); err != nil {
				log.Printf("Reply sequence=%d: %v", r.Sequence, err)
			}
		},
		OnClose: func(info neta.ConnectionInfo, cause error) {
			log.Printf("connection closed: system_id=%q cause=%v", info.Peer.SystemID, cause)
		},
	}
	server, err := neta.NewServer(settings)
	if err != nil {
		return fmt.Errorf("validate server config: %w", err)
	}
	if err := server.Start(); err != nil {
		return fmt.Errorf("Server.Start: %w", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Stop(stopCtx); err != nil {
			log.Printf("Server.Stop: %v", err)
		}
	}()
	if server.Addr() == nil {
		return fmt.Errorf("server listening address is nil")
	}
	log.Printf("listening on %s; pair with examples/client-config -addr %q", server.Addr(), server.Addr().String())
	<-ctx.Done()
	return nil
}
