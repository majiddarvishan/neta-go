package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"time"

	neta "github.com/majiddarvishan/neta-go"
)

type completionResult struct {
	response neta.Response
	err      error
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("client-diagnostics", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:2775", "paired server-diagnostics TCP address")
	id := fs.String("system-id", "neta-diagnostics", "Bind SystemID")
	mode := fs.String("mode", "ok", "ok, timeout, panic or server-panic (application-recovered panics are opt-in)")
	timeout := fs.Duration("timeout", 2*time.Second, "RequestTimeout, must be positive")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional args: %v", fs.Args())
	}
	if *timeout <= 0 || *timeout > time.Minute {
		return fmt.Errorf("-timeout must be between 1ns and 1m")
	}
	switch *mode {
	case "ok", "timeout", "panic", "server-panic":
	default:
		return fmt.Errorf("-mode must be ok, timeout, panic or server-panic")
	}
	rootCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSignals()
	ctx, cancel := context.WithTimeout(rootCtx, 30*time.Second)
	defer cancel()
	client, err := neta.NewClient(neta.ClientConfig{
		Address: *addr, SystemID: *id, BindType: neta.BindUniDirectional,
		Session: neta.SessionConfig{RequestTimeout: timeout},
		Handlers: neta.Handlers{
			OnClose: func(info neta.ConnectionInfo, cause error) {
				log.Printf("OnClose: connection_id=%d cause=%v", info.ID, cause)
			},
			OnInternalError: func(e neta.InternalError) {
				log.Printf("OnInternalError: scope=%v connection_id=%v cause=%v stack=%s", e.Scope, e.ConnectionID, e.Cause, e.Stack)
			},
		},
	})
	if err != nil {
		return fmt.Errorf("NewClient: %w", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer stopCancel()
		if stopErr := client.Stop(stopCtx); stopErr != nil {
			log.Printf("Client.Stop: %v", stopErr)
		}
		if err := client.WaitCallbacks(stopCtx); err != nil {
			log.Printf("Client.WaitCallbacks: %v", err)
		}
		log.Printf("Stats: %+v", client.Stats())
	}()
	connectCtx, connectCancel := context.WithTimeout(ctx, 10*time.Second)
	err = client.Connect(connectCtx)
	connectCancel()
	if err != nil {
		return fmt.Errorf("Connect: %w", err)
	}
	payload := []byte("diagnostics:echo")
	if *mode == "timeout" {
		payload = []byte("no-response:demo")
	}
	if *mode == "server-panic" {
		payload = []byte("panic:demo")
	}
	resultCh := make(chan completionResult, 1)
	err = client.RequestAsync(ctx, payload, func(r neta.Response, completionErr error) {
		defer func() {
			if value := recover(); value != nil {
				log.Printf("application recovered its Completion panic: %v", value)
				resultCh <- completionResult{err: fmt.Errorf("application Completion panic: %v", value)}
			}
		}()
		if *mode == "panic" {
			panic("intentional demo Completion panic")
		}
		resultCh <- completionResult{response: r, err: completionErr}
	})
	if err != nil {
		return fmt.Errorf("RequestAsync admission: %w", err)
	}
	log.Printf("Request locally admitted; waiting for Completion (not proof of delivery)")
	select {
	case result := <-resultCh:
		log.Printf("Stats: %+v", client.Stats())
		if *mode == "panic" {
			if result.err == nil {
				return fmt.Errorf("expected application-recovered Completion panic")
			}
			return nil
		}
		if result.err != nil {
			if *mode == "timeout" && errors.Is(result.err, neta.ErrRequestTimeout) {
				log.Printf("expected RequestTimeout occurred: %v", result.err)
				return nil
			}
			return fmt.Errorf("unexpected Completion error: %w", result.err)
		}
		if *mode == "timeout" {
			return fmt.Errorf("timeout mode received Response; paired server must use -drop-timeout-demo=true")
		}
		if *mode == "server-panic" {
			if result.response.Status != neta.StatusFailed {
				return fmt.Errorf("server-panic requires -panic-on-request=true and a failed Response")
			}
			log.Printf("peer application recovered its own panic and returned failure")
			return nil
		}
		if result.response.Sequence == 0 || result.response.Status != neta.StatusOK {
			return fmt.Errorf("Completion: invalid sequence/status %d/%d", result.response.Sequence, result.response.Status)
		}
		log.Printf("Completion sequence=%d status=%d payload=%q", result.response.Sequence, result.response.Status, result.response.Payload)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
