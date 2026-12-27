// Command server-bind-validator demonstrates a demo-only SystemID allowlist.
// An allowlist is NOT authentication: Bind has no cryptographic proof.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"time"

	neta "github.com/majiddarvishan/neta-go"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func parseAllowlist(text string) (map[string]struct{}, error) {
	allowed := make(map[string]struct{})
	for _, token := range strings.Split(text, ",") {
		id := strings.TrimSpace(token)
		if id == "" || len(id) > 20 || strings.ContainsRune(id, 0) {
			return nil, fmt.Errorf("allowlist identity must be 1..20 bytes, nonempty and NUL-free")
		}
		if _, duplicate := allowed[id]; duplicate {
			return nil, fmt.Errorf("duplicate configured SystemID in allowlist")
		}
		allowed[id] = struct{}{}
	}
	return allowed, nil
}

func run(args []string) error {
	fs := flag.NewFlagSet("server-bind-validator", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:2775", "TCP listening address")
	allow := fs.String("allow", "neta-client-config,neta-reconnect,neta-concurrent", "comma-separated demonstration System IDs")
	version := fs.String("protocol", "v2", "v1 only, or v2 (accepts v1 and v2 binds)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional args: %v", fs.Args())
	}
	allowed, err := parseAllowlist(*allow)
	if err != nil {
		return err
	}
	var selected neta.ProtocolVersion
	switch strings.ToLower(*version) {
	case "v1":
		selected = neta.ProtocolV1
		for id := range allowed {
			if len(id) > 19 {
				return fmt.Errorf("allowlisted SystemID %q is too long for V1 (19 bytes)", id)
			}
		}
	case "v2":
		selected = neta.ProtocolV2
	default:
		return fmt.Errorf("unknown protocol %q: choose v1 or v2", *version)
	}
	settings := neta.ServerConfig{
		ListenAddress: *listen,
		ValidateBind: func(_ context.Context, info neta.BindInfo) error {
			if _, ok := allowed[info.SystemID]; !ok {
				log.Printf("Bind rejected by demo allowlist (ID not authorized)")
				return fmt.Errorf("demo allowlist rejects this SystemID")
			}
			log.Printf("Bind accepted by demo allowlist: identity=%q", info.SystemID)
			return nil
		},
		Handlers: neta.Handlers{
			OnClose: func(_ neta.ConnectionInfo, cause error) { log.Printf("connection closed: cause=%v", cause) },
			OnBound: func(conn neta.Connection) {
				log.Printf("Bound: system_id=%q protocol=%d", conn.Info().Peer.SystemID, conn.Info().Peer.Version)
			},
			OnRequest: func(req neta.IncomingRequest) {
				if bytes.HasPrefix(req.Payload, []byte("event:")) {
					return
				}
				if err := req.Reply(append([]byte("echo: "), req.Payload...), neta.StatusOK); err != nil {
					log.Printf("Reply: %v", err)
				}
			},
		},
	}
	if selected == neta.ProtocolV1 {
		settings.Versions = []neta.ProtocolVersion{selected}
	}
	server, err := neta.NewServer(settings)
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
	log.Printf("listening on %s; allowlist is demonstrative, not secure authentication", server.Addr())
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSignals()
	<-ctx.Done()
	return nil
}
