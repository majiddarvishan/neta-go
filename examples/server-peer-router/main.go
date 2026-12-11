// Command server-peer-router demonstrates a config-driven neta-go
// listener with bounded concurrency and routing to multiple peer Sessions.
// It is independent of any particular application protocol.
package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"time"

	neta "github.com/majiddarvishan/neta-go/v2"
)

func buildServer(cfg demoConfig, registry *peerRegistry) (*neta.Server, error) {
	preBind, _ := time.ParseDuration(cfg.PreBindTimeout)
	frameTimeout, _ := time.ParseDuration(cfg.FrameTimeout)
	writeTimeout, _ := time.ParseDuration(cfg.WriteTimeout)
	reqTimeout, _ := time.ParseDuration(cfg.RequestTimeout)
	version := neta.ProtocolVersionV2
	if cfg.ProtocolVersion == "v1" {
		version = neta.ProtocolVersionV1
	}
	options := []neta.ServerOption{
		neta.WithServerListenAddress(cfg.ListenAddress),
		neta.WithServerPreBindHandshakeTimeout(preBind),
		neta.WithServerMaxBoundSessions(cfg.MaxBoundSessions),
		neta.WithServerMaxPendingPreBindSessions(cfg.MaxPendingPreBind),
		neta.WithServerApplicationWorkers(cfg.ApplicationWorkers),
		neta.WithServerCompletionWorkers(cfg.CompletionWorkers),
		neta.WithServerOnCloseWorkers(cfg.OnCloseWorkers),
		neta.WithServerOnCloseEventCredits(cfg.OnCloseCredits),
		neta.WithServerMaxAggregateQueuedApplicationBytes(cfg.QueueBytes),
		neta.WithServerMaxAggregateQueuedApplicationFrames(cfg.QueueFrames),
		neta.WithServerSessionOptions(
			neta.WithProtocolVersion(version),
			neta.WithFrameAssemblyTimeout(frameTimeout),
			neta.WithWriteTimeout(writeTimeout),
			neta.WithRequestTimeout(reqTimeout),
			neta.WithApplicationCallbackConcurrency(cfg.AppConcurrency),
			neta.WithMaxIncomingApplicationFrames(cfg.MaxIncomingFrames),
		),
		neta.WithBindValidator(registry.validateBind),
		neta.WithServerOnBoundHandler(func(systemID string) {
			log.Printf("peer Bound: bind_id=%q", systemID)
		}),
		neta.WithServerOnCloseHandler(func(systemID string, cause error, _ neta.SessionDiagnostics) {
			log.Printf("peer Closed: bind_id=%q cause=%v", systemID, cause)
		}),
		neta.WithServerOnRequestHandler(func(_ string, r neta.Request) {
			// An echo keeps the existing example Client usable for a demo.
			// Real application handlers must use the approved application Protobuf,
			// durable outcomes, bounded handoff and business correlation IDs.
			if bytes.HasPrefix(r.Payload, []byte("event:")) {
				return
			}
			if err := registry.server.SendResponse(r, append([]byte("echo: "), r.Payload...), 0); err != nil {
				log.Printf("demo response failed: %v", err)
			}
		}),
	}
	server, err := neta.NewServer(options...)
	if err != nil {
		return nil, err
	}
	registry.server = server // before Start: handlers and console run only after Start
	return server, nil
}

func consoleCommands(ctx context.Context, registry *peerRegistry) {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1024), 64<<10)
	log.Printf("demo commands: list | send <route-key> <text> | help; Ctrl-C to stop")
	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "help" {
			log.Printf("list | send <route-key> <text> | help")
			continue
		}
		if line == "list" {
			for _, peer := range registry.peers() {
				log.Printf("peer id=%s bind=%s online=%t", peer.PeerID, peer.SystemID, peer.Online)
			}
			continue
		}
		parts := strings.SplitN(line, " ", 3)
		if len(parts) != 3 || parts[0] != "send" || parts[1] == "" || parts[2] == "" {
			if line != "" {
				log.Printf("invalid command (use list or send <route-key> <text>)")
			}
			continue
		}
		peerID, seq, err := registry.dispatch(parts[1], []byte(parts[2]), func(resp neta.Response, completionErr error) {
			log.Printf("outbound completion: response_seq=%d status=%d err=%v (not a business ACK)",
				resp.Sequence, resp.Status, completionErr)
		})
		if err != nil {
			log.Printf("route=%q peer=%q not admitted: %v", parts[1], peerID, err)
		} else {
			log.Printf("route=%q peer=%q sequence=%d locally admitted (not delivered/processed)",
				parts[1], peerID, seq)
		}
	}
	if err := scanner.Err(); err != nil {
		log.Printf("console disabled: %v", err)
	}
}

func run(ctx context.Context, args []string) error {
	cfg, err := parseConfig(args)
	if err != nil {
		return err
	}
	registry := newPeerRegistry(cfg)
	srv, err := buildServer(cfg, registry)
	if err != nil {
		return fmt.Errorf("NewServer: %w", err)
	}
	if err := srv.Start(); err != nil {
		return fmt.Errorf("Server.Start: %w", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Stop(stopCtx); err != nil {
			log.Printf("Server.Stop: %v", err)
		}
	}()
	log.Printf("internal neta listener=%s configured_peers=%d routes=%d", srv.Addr(), len(cfg.Peers), len(cfg.Routes))
	go consoleCommands(ctx, registry)
	select {
	case <-ctx.Done():
		return nil
	case <-srv.AcceptDone():
		if err := srv.AcceptErr(); err != nil {
			return fmt.Errorf("Accept: %w", err)
		}
		return nil
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
