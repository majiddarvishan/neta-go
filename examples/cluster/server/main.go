// Command server is the cluster server. Run one per config file:
//
//	go run ./server -config config/server-a.json
//	go run ./server -config config/server-b.json
//
// Type "help" for console commands (send to / load one client by SystemID).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/majiddarvishan/neta-go/examples/cluster/internal/common"
	"github.com/majiddarvishan/neta-go/examples/cluster/internal/serverapp"
)

func main() {
	configPath := flag.String("config", "config/server-a.json", "JSON config (validated with goconfig)")
	flag.Parse()
	if err := run(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, "server:", err)
		os.Exit(1)
	}
}

func run(configPath string) error {
	config, err := common.LoadConfig(configPath, serverapp.Schema)
	if err != nil {
		return err
	}
	app, err := serverapp.New(config)
	if err != nil {
		return err
	}
	if err := app.Start(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go app.Report(ctx)
	go app.RunConsole(ctx, os.Stdin, stop)
	<-ctx.Done()

	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return app.Stop(stopCtx)
}
