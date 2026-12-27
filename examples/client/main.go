package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"time"

	"github.com/majiddarvishan/neta-go"
)

type completionResult struct {
	response neta.Response
	err      error
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	address := flag.String("addr", "127.0.0.1:2775", "Server TCP address")
	systemID := flag.String("system-id", "neta-example-client", "Client Bind System ID")
	flag.Parse()
	processCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stopSignals()
	requestTimeout := 15 * time.Second
	client, err := neta.NewClient(neta.ClientConfig{
		Address: *address, SystemID: *systemID, BindType: neta.BindUniDirectional,
		Session: neta.SessionConfig{RequestTimeout: &requestTimeout},
		Handlers: neta.Handlers{
			OnBound: func(conn neta.Connection) {
				log.Printf("bound: connection_id=%d remote=%v", conn.Info().ID, conn.Info().Peer.RemoteAddr)
			},
			OnClose: func(info neta.ConnectionInfo, cause error) {
				log.Printf("connection closed: id=%d cause=%v", info.ID, cause)
			},
		},
	})
	if err != nil {
		return fmt.Errorf("construct Client: %w", err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if stopErr := client.Stop(stopCtx); stopErr != nil {
			log.Printf("Client Stop: %v", stopErr)
		}
	}()
	connectCtx, cancelConnect := context.WithTimeout(processCtx, 10*time.Second)
	err = client.Connect(connectCtx)
	cancelConnect()
	if err != nil {
		return fmt.Errorf("connect and Bind: %w", err)
	}
	conn, ok := client.Connection()
	if !ok {
		return fmt.Errorf("Connect returned successfully but no Bound connection is available")
	}
	completed := make(chan completionResult, 1)
	if err := client.RequestAsync(processCtx, []byte("hello from neta-go"), func(response neta.Response, completionErr error) {
		completed <- completionResult{response: response, err: completionErr}
	}); err != nil {
		return fmt.Errorf("RequestAsync: %w", err)
	}
	log.Printf("Request admitted locally; peer delivery not confirmed")
	if err := client.SendOneWay([]byte("event: client-started")); err != nil {
		return fmt.Errorf("SendOneWay: %w", err)
	}
	log.Printf("one-way admitted locally; no Completion is expected")
	select {
	case result := <-completed:
		if result.err != nil {
			return fmt.Errorf("Request completed with error: %w", result.err)
		}
		if result.response.Status != neta.StatusOK || result.response.Sequence == 0 || result.response.ConnectionID != conn.Info().ID {
			return fmt.Errorf("Request returned invalid status/sequence: %d/%d", result.response.Status, result.response.Sequence)
		}
		log.Printf("Completion sequence=%d payload=%q", result.response.Sequence, result.response.Payload)
	case <-processCtx.Done():
		return nil
	}
	log.Printf("client is running; press Ctrl-C to gracefully Unbind and stop")
	<-processCtx.Done()
	return nil
}
