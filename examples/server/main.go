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

	"github.com/majiddarvishan/neta-go"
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
	writeTimeout := 15 * time.Second
	server, err := neta.NewServer(neta.ServerConfig{
		ListenAddress: *listenAddress,
		ValidateBind: func(_ context.Context, info neta.BindInfo) error {
			if info.SystemID == "" {
				return fmt.Errorf("Bind System ID must not be empty")
			}
			log.Printf("Bind request: system_id=%q remote=%v", info.SystemID, info.RemoteAddr)
			return nil
		},
		Session: neta.SessionConfig{WriteTimeout: &writeTimeout},
		Handlers: neta.Handlers{
			OnBound: func(conn neta.Connection) {
				log.Printf("connection bound: system_id=%q remote=%v", conn.Info().Peer.SystemID, conn.Info().Peer.RemoteAddr)
			},
			OnRequest: func(request neta.IncomingRequest) {
				if bytes.HasPrefix(request.Payload, []byte("event:")) {
					log.Printf("one-way event sequence=%d payload=%q", request.Sequence, request.Payload)
					return
				}
				if err := request.Reply(append([]byte("echo: "), request.Payload...), neta.StatusOK); err != nil {
					log.Printf("Reply sequence=%d: %v", request.Sequence, err)
				}
			},
			OnClose: func(info neta.ConnectionInfo, cause error) {
				log.Printf("connection closed: system_id=%q cause=%v", info.Peer.SystemID, cause)
			},
		},
	})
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
