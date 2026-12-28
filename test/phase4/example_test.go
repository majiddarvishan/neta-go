package phase4_test

import (
	"context"
	"errors"
	"fmt"
	"time"

	neta "github.com/majiddarvishan/neta-go"
)

func Example_delayedResponse() {
	requests := make(chan neta.IncomingRequest, 1)
	server, err := neta.NewServer(neta.ServerConfig{ListenAddress: "127.0.0.1:0", Handlers: neta.Handlers{OnRequest: func(req neta.IncomingRequest) { requests <- req }}})
	if err != nil {
		panic(err)
	}
	if err := server.Start(); err != nil {
		panic(err)
	}
	client, err := neta.NewClient(neta.ClientConfig{Address: server.Addr().String(), SystemID: "delayed-example", Handlers: neta.Handlers{OnRequest: func(neta.IncomingRequest) {}}})
	if err != nil {
		panic(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	defer func() {
		stop, abort := context.WithCancel(context.Background())
		abort()
		_ = client.Stop(stop)
		_ = server.Stop(stop)
		_ = client.WaitCallbacks(ctx)
		_ = server.WaitCallbacks(ctx)
	}()
	if err := client.Connect(ctx); err != nil {
		panic(err)
	}
	responses := make(chan string, 1)
	go func() {
		response, err := client.Request(ctx, []byte("work"), neta.WithMaxResponseBytes(4096))
		if err != nil {
			responses <- err.Error()
			return
		}
		responses <- string(response.Payload)
	}()
	request := <-requests
	token, reply := request.ResponseToken(), request.Reply
	// Both routes address the original generation. The application, not NETA,
	// prevents replying twice when work can finish through multiple paths.
	replied := false
	send := func() error {
		if replied {
			return errors.New("application: duplicate response suppressed")
		}
		if err := server.SendResponse(token, []byte("delayed result"), neta.StatusOK); err != nil {
			return err
		}
		replied = true
		return nil
	}
	fmt.Println("Busy is transport-only:", errors.Is(reply(nil, neta.StatusBusy), neta.ErrProtocol))
	if err := send(); err != nil {
		panic(err)
	}
	fmt.Println(<-responses)
	fmt.Println(send())
	canceled, abort := context.WithCancel(ctx)
	abort()
	_, err = client.Request(canceled, nil)
	var requestError *neta.RequestError
	fmt.Println("not sent:", errors.As(err, &requestError) && requestError.SendState == neta.NotSent, "canceled:", errors.Is(err, context.Canceled))
	// Output:
	// Busy is transport-only: true
	// delayed result
	// application: duplicate response suppressed
	// not sent: true canceled: true
}
