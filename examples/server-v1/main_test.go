package main

import (
	"context"
	"testing"
	"time"

	neta "github.com/majiddarvishan/neta-go"
)

func TestServerV1RejectsPositionalArgs(t *testing.T) {
	if err := run([]string{"unexpected"}); err == nil {
		t.Fatal("expected argument rejection")
	}
}

func TestV1OnlyServerRejectsV2ClientWithoutIdentityCollision(t *testing.T) {
	server, err := neta.NewServer(neta.ServerConfig{ListenAddress: "127.0.0.1:0", Versions: []neta.ProtocolVersion{neta.ProtocolV1}, Handlers: neta.Handlers{OnRequest: func(req neta.IncomingRequest) { _ = req.Reply(req.Payload, neta.StatusOK) }}})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Stop(ctx); err != nil {
			t.Errorf("Stop: %v", err)
		}
	}()
	for _, tc := range []struct {
		version neta.ProtocolVersion
		id      string
		valid   bool
	}{
		{neta.ProtocolV1, "v1-accepted", true},
		{neta.ProtocolV2, "v2-rejected", false},
	} {
		client, err := neta.NewClient(neta.ClientConfig{Address: server.Addr().String(), SystemID: tc.id, Version: tc.version, BindType: neta.BindUniDirectional})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = client.Connect(ctx)
		cancel()
		if (err == nil) != tc.valid {
			t.Errorf("version=%d id=%q expected accepted=%v got error=%v", tc.version, tc.id, tc.valid, err)
		}
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := client.Stop(stopCtx); err != nil {
			t.Logf("Client.Stop after Bind result: %v", err)
		}
		stopCancel()
	}
}
