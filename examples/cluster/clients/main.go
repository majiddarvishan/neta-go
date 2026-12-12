// Command clients runs a fleet of Clients connected to several servers:
//
//	go run ./clients -config config/clients.json
//
// The "load" section chooses which Clients send; the console can start more
// load from any Client and change the rate live (type "help").
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/majiddarvishan/neta-go/examples/cluster/internal/clientapp"
	"github.com/majiddarvishan/neta-go/examples/cluster/internal/common"
)

func main() {
	configPath := flag.String("config", "config/clients.json", "JSON config (validated with goconfig)")
	flag.Parse()
	if err := run(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, "clients:", err)
		os.Exit(1)
	}
}

func run(configPath string) error {
	config, err := common.LoadConfig(configPath, clientapp.Schema)
	if err != nil {
		return err
	}
	app, err := clientapp.New(config)
	if err != nil {
		return err
	}
	senders, autoStart, spec, err := app.ConfiguredLoad()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	app.Start(ctx)
	go app.Report(ctx)
	go app.RunConsole(ctx, os.Stdin, stop)
	if autoStart && len(senders) > 0 {
		go func() {
			results, err := app.Load(ctx, senders, spec)
			if err != nil {
				fmt.Fprintln(os.Stderr, "load:", err)
				return
			}
			for name, r := range results {
				fmt.Printf("configured load from %s done: %d requests in %v\n", name, r.Sent, r.Elapsed.Round(time.Millisecond))
			}
		}()
	}
	<-ctx.Done()

	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	app.Stop(stopCtx)
	return nil
}
