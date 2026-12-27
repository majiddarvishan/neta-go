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
	fs := flag.NewFlagSet("server-diagnostics", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:2775", "TCP listening address")
	dropTimeout := fs.Bool("drop-timeout-demo", false, "opt in to withholding Responses for no-response: Requests")
	allowPanic := fs.Bool("panic-on-request", false, "opt in to an application-recovered OnRequest panic for panic: Requests")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}
	server, err := neta.NewServer(neta.ServerConfig{ListenAddress: *listen, Handlers: neta.Handlers{
		OnBound: func(conn neta.Connection) {
			log.Printf("OnBound: SystemID=%q connection_id=%d", conn.Info().Peer.SystemID, conn.Info().ID)
		},
		OnRequest: func(r neta.IncomingRequest) {
			defer func() {
				if value := recover(); value != nil {
					log.Printf("application recovered its OnRequest panic: %v", value)
					if err := r.Reply([]byte("application handler failed"), neta.StatusFailed); err != nil {
						log.Printf("failure Reply: %v", err)
					}
				}
			}()
			log.Printf("OnRequest: system_id=%q sequence=%d bytes=%d", r.Conn.Info().Peer.SystemID, r.Sequence, len(r.Payload))
			if *allowPanic && bytes.HasPrefix(r.Payload, []byte("panic:")) {
				panic("intentional server diagnostics demo panic")
			}
			if *dropTimeout && bytes.HasPrefix(r.Payload, []byte("no-response:")) {
				log.Printf("withholding response sequence=%d to demonstrate Client RequestTimeout", r.Sequence)
				return
			}
			if err := r.Reply(append([]byte("echo: "), r.Payload...), neta.StatusOK); err != nil {
				log.Printf("Reply sequence=%d failed: %v", r.Sequence, err)
			}
		},
		OnClose: func(info neta.ConnectionInfo, cause error) {
			log.Printf("OnClose: system_id=%q connection_id=%d cause=%v", info.Peer.SystemID, info.ID, cause)
		},
		OnInternalError: func(e neta.InternalError) {
			log.Printf("OnInternalError: scope=%v connection_id=%v cause=%v stack=%s", e.Scope, e.ConnectionID, e.Cause, e.Stack)
		},
	}})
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
		if err := server.WaitCallbacks(stopCtx); err != nil {
			log.Printf("Server.WaitCallbacks: %v", err)
		}
		log.Printf("Stats: %+v", server.Stats())
	}()
	log.Printf("listening on %s; panic-on-request=%v drop-timeout-demo=%v", server.Addr(), *allowPanic, *dropTimeout)
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSignals()
	<-ctx.Done()
	return nil
}
