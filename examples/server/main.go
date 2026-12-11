// Command server demonstrates the public neta Server API for the
// companion examples/client program.
//
// It accepts non-empty Bind System IDs for demonstration only. Production
// services should apply their own identity/authentication policy in the
// BindValidator.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"time"

	"github.com/majiddarvishan/neta-go/v2"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	listenAddress := flag.String("listen", "127.0.0.1:2775", "TCP listen address")
	flag.Parse()

	processCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSignals()

	// Handlers run only after Start, so they may use server; declare it first.
	var server *neta.Server
	server, err := neta.NewServer(
		neta.WithServerListenAddress(*listenAddress),
		neta.WithBindValidator(func(info neta.BindInfo) error {
			if info.SystemID == "" {
				return fmt.Errorf("Bind System ID must not be empty")
			}
			log.Printf("Bind request: system_id=%q remote=%v", info.SystemID, info.RemoteAddr)
			return nil
		}),
		neta.WithServerOnBoundHandler(func(systemID string) {
			if info, ok := server.Connection(systemID); ok {
				log.Printf("connection bound: system_id=%q remote=%v", systemID, info.RemoteAddr)
			}
		}),
		neta.WithServerOnRequestHandler(func(systemID string, request neta.Request) {
			// The example uses an application-level prefix to distinguish a
			// one-way event from a Request that expects a Response.
			if bytes.HasPrefix(request.Payload, []byte("event:")) {
				log.Printf("one-way event sequence=%d payload=%q", request.Sequence, request.Payload)
				return
			}

			responsePayload := append([]byte("echo: "), request.Payload...)
			if sendErr := server.SendResponse(request, responsePayload, neta.StatusOK); sendErr != nil {
				log.Printf("SendResponse sequence=%d: %v", request.Sequence, sendErr)
			}
		}),
		neta.WithServerOnCloseHandler(func(systemID string, cause error, _ neta.SessionDiagnostics) {
			log.Printf("connection closed: system_id=%q cause=%v", systemID, cause)
		}),
		neta.WithServerSessionOptions(
			neta.WithWriteTimeout(15*time.Second),
		),
	)
	if err != nil {
		return fmt.Errorf("construct Server: %w", err)
	}

	if err := server.Start(); err != nil {
		return fmt.Errorf("start Server: %w", err)
	}
	address := server.Addr()
	if address == nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Stop(stopCtx)
		return fmt.Errorf("Server started without a listener address")
	}
	log.Printf("listening on %s; start examples/client with -addr %q", address, address.String())

	<-processCtx.Done()

	stopCtx, cancelStop := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelStop()
	if err := server.Stop(stopCtx); err != nil {
		return fmt.Errorf("graceful Server Stop: %w", err)
	}
	log.Printf("Server stopped")
	return nil
}
