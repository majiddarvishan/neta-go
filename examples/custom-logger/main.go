// Command custom-logger shows how to give neta-go your own logger.
//
// The library logs through the small neta.Logger interface. When no logger
// is configured it stays silent; a *slog.Logger is accepted directly; any
// other logging library is plugged in through a tiny adapter. This example
// uses github.com/majiddarvishan/fluxlog (zerolog based) via fluxlogAdapter.
//
// It is self-contained: one process starts a Server on a loopback port,
// connects a Client, performs one Request/Response, closes the Session and
// stops both owners so every lifecycle event is logged.
//
//	cd examples/custom-logger
//	go run . -logger=fluxlog   # your own logger (default)
//	go run . -logger=slog      # standard library *slog.Logger, no adapter
//	go run . -logger=none      # no logger: the library logs nothing
//
// This directory is its own Go module so that the root neta-go module keeps
// zero third-party dependencies.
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
	"github.com/majiddarvishan/neta-go/v2"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	kind := flag.String("logger", "fluxlog", "logger handed to neta: fluxlog, slog or none")
	flag.Parse()

	logger, closeLogger, err := buildLogger(*kind)
	if err != nil {
		return err
	}
	defer closeLogger()

	// The same option shape is used for every case. A nil logger (the "none"
	// case) is identical to not passing the option at all.
	var serverOptions []neta.ServerOption
	var clientOptions []neta.ClientOption
	if logger != nil {
		serverOptions = append(serverOptions, neta.WithServerLogger(logger))
		clientOptions = append(clientOptions, neta.WithClientLogger(logger))
	}

	var server *neta.Server // handlers run only after Start
	server, err = neta.NewServer(append([]neta.ServerOption{
		neta.WithServerListenAddress("127.0.0.1:0"),
		neta.WithServerOnRequestHandler(func(systemID string, req neta.Request) {
			_ = server.SendResponse(req, append([]byte("echo: "), req.Payload...), neta.StatusOK)
		}),
	}, serverOptions...)...)
	if err != nil {
		return fmt.Errorf("NewServer: %w", err)
	}
	if err := server.Start(); err != nil {
		return fmt.Errorf("Server.Start: %w", err)
	}
	defer stop("Server", server.Stop)

	client, err := neta.NewClient(append([]neta.ClientOption{
		neta.WithClientAddress(server.Addr().String()),
		neta.WithClientSystemID("custom-logger-demo"),
	}, clientOptions...)...)
	if err != nil {
		return fmt.Errorf("NewClient: %w", err)
	}
	defer stop("Client", client.Stop)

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

	// Close the Session explicitly so the "session closed" events are logged
	// on both sides before the owners stop.
	if session, ok := client.CurrentSession(); ok {
		session.Close()
		<-session.Done()
	}
	return nil
}

// buildLogger returns the neta.Logger for kind (nil for "none") and a
// function that releases it.
func buildLogger(kind string) (neta.Logger, func(), error) {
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
		// *slog.Logger implements neta.Logger as is.
		return slog.New(slog.NewTextHandler(os.Stdout, nil)), func() {}, nil
	case "none":
		return nil, func() {}, nil
	default:
		return nil, nil, fmt.Errorf("unknown -logger %q (want fluxlog, slog or none)", kind)
	}
}

func stop(name string, stopFn func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := stopFn(ctx); err != nil {
		log.Printf("%s.Stop: %v", name, err)
	}
}
