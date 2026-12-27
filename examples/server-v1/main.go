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

	neta "github.com/majiddarvishan/neta-go"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("server-v1", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:2775", "V1-only TCP listen address")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}
	server, err := neta.NewServer(neta.ServerConfig{
		ListenAddress: *listen, Versions: []neta.ProtocolVersion{neta.ProtocolV1},
		ValidateBind: func(_ context.Context, info neta.BindInfo) error {
			if len(info.SystemID) == 0 || len(info.SystemID) > 19 {
				return fmt.Errorf("V1 SystemID exceeds 19-byte boundary")
			}
			log.Printf("valid V1 Bind identity=%q", info.SystemID)
			return nil
		},
		Handlers: neta.Handlers{
			OnBound: func(conn neta.Connection) {
				log.Printf("V1 Bound system_id=%q protocol=%d", conn.Info().Peer.SystemID, conn.Info().Peer.Version)
			},
			OnRequest: func(r neta.IncomingRequest) {
				if bytes.HasPrefix(r.Payload, []byte("event:")) {
					return
				}
				if err := r.Reply(append([]byte("echo: "), r.Payload...), neta.StatusOK); err != nil {
					log.Printf("Reply: %v", err)
				}
			},
		},
	})
	if err != nil {
		return fmt.Errorf("NewServer: %w", err)
	}
	if err := server.Start(); err != nil {
		return fmt.Errorf("Server.Start: %w", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if stopErr := server.Stop(stopCtx); stopErr != nil {
			log.Printf("Server.Stop: %v", stopErr)
		}
	}()
	log.Printf("listening on %s; V1 ONLY (V2 Bind rejected), pair with examples/client-v1", server.Addr())
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSignals()
	<-ctx.Done()
	return nil
}
