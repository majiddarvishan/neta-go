package neta_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/majiddarvishan/neta-go/v2"
)

// Example_quickStart is the README quick start; it is compiled and run by
// go test so the snippet cannot drift from the API.
func Example_quickStart() {
	var server *neta.Server // handlers run only after Start
	server, err := neta.NewServer(
		neta.WithServerListenAddress("127.0.0.1:0"),
		neta.WithServerOnRequestHandler(func(systemID string, req neta.Request) {
			_ = server.SendResponse(req, append([]byte("echo: "), req.Payload...), neta.StatusOK)
		}),
	)
	if err != nil {
		log.Fatal(err)
	}
	if err := server.Start(); err != nil {
		log.Fatal(err)
	}
	defer server.Stop(context.Background())

	client, err := neta.NewClient(
		neta.WithClientAddress(server.Addr().String()),
		neta.WithClientSystemID("quick-start"),
	)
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
