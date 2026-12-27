package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"os"
	"time"

	"github.com/majiddarvishan/fluxlog"
	"github.com/majiddarvishan/neta-go"
)

type applicationLogger interface {
	Debug(string, ...any)
	Info(string, ...any)
	Warn(string, ...any)
	Error(string, ...any)
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	kind := flag.String("logger", "fluxlog", "application event logger: fluxlog, slog or none")
	flag.Parse()
	logger, closeLogger, err := buildLogger(*kind)
	if err != nil {
		return err
	}
	defer closeLogger()
	handlers := func(owner string) neta.Handlers {
		return neta.Handlers{
			OnBound: func(conn neta.Connection) {
				if logger != nil {
					logger.Info("connection bound", "owner", owner, "connection_id", uint64(conn.Info().ID))
				}
			},
			OnClose: func(info neta.ConnectionInfo, cause error) {
				if logger != nil {
					logger.Info("connection closed", "owner", owner, "connection_id", uint64(info.ID), "cause", cause)
				}
			},
			OnInternalError: func(e neta.InternalError) {
				if logger != nil {
					logger.Error("internal error", "owner", owner, "scope", e.Scope, "cause", e.Cause, "stack", string(e.Stack))
				}
			},
		}
	}
	serverHandlers := handlers("Server")
	serverHandlers.OnRequest = func(req neta.IncomingRequest) {
		if err := req.Reply(append([]byte("echo: "), req.Payload...), neta.StatusOK); err != nil && logger != nil {
			logger.Error("Reply", "cause", err)
		}
	}
	server, err := neta.NewServer(neta.ServerConfig{ListenAddress: "127.0.0.1:0", Handlers: serverHandlers})
	if err != nil {
		return fmt.Errorf("NewServer: %w", err)
	}
	if err := server.Start(); err != nil {
		return fmt.Errorf("Server.Start: %w", err)
	}
	defer stop("Server", server.Stop, server.WaitCallbacks)
	client, err := neta.NewClient(neta.ClientConfig{Address: server.Addr().String(), SystemID: "custom-logger-demo", BindType: neta.BindUniDirectional, Handlers: handlers("Client")})
	if err != nil {
		return fmt.Errorf("NewClient: %w", err)
	}
	defer stop("Client", client.Stop, client.WaitCallbacks)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		return fmt.Errorf("Connect: %w", err)
	}
	response, err := client.Request(ctx, []byte("hello"))
	if err != nil {
		return fmt.Errorf("Request: %w", err)
	}
	fmt.Printf("response: status=%d payload=%q\n", response.Status, response.Payload)
	if conn, ok := client.Connection(); ok {
		conn.Close()
	}
	return nil
}

func buildLogger(kind string) (applicationLogger, func(), error) {
	switch kind {
	case "fluxlog":
		config := fluxlog.DefaultConfig()
		config.Service = "neta-example"
		config.Level = fluxlog.DebugLevel
		logger, err := fluxlog.New(config)
		if err != nil {
			return nil, nil, fmt.Errorf("fluxlog.New: %w", err)
		}
		return newFluxlogAdapter(logger), func() { _ = logger.Close() }, nil
	case "slog":
		return slog.New(slog.NewTextHandler(os.Stdout, nil)), func() {}, nil
	case "none":
		return nil, func() {}, nil
	default:
		return nil, nil, fmt.Errorf("unknown -logger %q (want fluxlog, slog or none)", kind)
	}
}

func stop(name string, stopFn, waitFn func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := stopFn(ctx); err != nil {
		log.Printf("%s.Stop: %v", name, err)
	}
	if err := waitFn(ctx); err != nil {
		log.Printf("%s.WaitCallbacks: %v", name, err)
	}
}
