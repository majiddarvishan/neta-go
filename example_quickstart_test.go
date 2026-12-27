package neta_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/majiddarvishan/neta-go"
)

func Example_quickStart() {
	server, err := neta.NewServer(neta.ServerConfig{
		ListenAddress: "127.0.0.1:0",
		Handlers: neta.Handlers{OnRequest: func(req neta.IncomingRequest) {
			_ = req.Reply(append([]byte("echo: "), req.Payload...), neta.StatusOK)
		}},
	})
	if err != nil {
		log.Fatal(err)
	}
	if err := server.Start(); err != nil {
		log.Fatal(err)
	}
	defer server.Stop(context.Background())
	client, err := neta.NewClient(neta.ClientConfig{Address: server.Addr().String(), SystemID: "quick-start", BindType: neta.BindUniDirectional})
	if err != nil {
		log.Fatal(err)
	}
	defer client.Stop(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		log.Fatal(err)
	}
	resp, err := client.Request(ctx, []byte("hello"))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(resp.Payload))
	// Output: echo: hello
}
