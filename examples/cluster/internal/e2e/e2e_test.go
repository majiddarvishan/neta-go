// Package e2e runs both cluster programs in one process: two servers, four
// Clients, load from chosen Clients and load pushed by a server to one Client.
package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/majiddarvishan/neta-go/examples/cluster/internal/clientapp"
	"github.com/majiddarvishan/neta-go/examples/cluster/internal/common"
	"github.com/majiddarvishan/neta-go/examples/cluster/internal/serverapp"
)

func writeConfig(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func startServer(t *testing.T, name string) *serverapp.App {
	t.Helper()
	path := writeConfig(t, name+".json", fmt.Sprintf(`{
		"name": %q, "listen": "127.0.0.1:0", "stats_interval": "1s",
		"logger": {"kind": "none"},
		"session": {"application_concurrency": 8, "max_outstanding_requests": 512}
	}`, name))
	config, err := common.LoadConfig(path, serverapp.Schema)
	if err != nil {
		t.Fatal(err)
	}
	app, err := serverapp.New(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = app.Stop(ctx)
	})
	return app
}

func TestClusterUnderLoad(t *testing.T) {
	a, b := startServer(t, "server-a"), startServer(t, "server-b")
	path := writeConfig(t, "clients.json", fmt.Sprintf(`{
		"logger": {"kind": "none"},
		"servers": [{"name": "a", "address": %q}, {"name": "b", "address": %q}],
		"clients": [
			{"system_id": "client-1", "server": "a"}, {"system_id": "client-2", "server": "a"},
			{"system_id": "client-3", "server": "b"}, {"system_id": "client-4", "server": "b"}
		],
		"client": {"session": {"completion_concurrency": 8, "max_outstanding_requests": 512}},
		"load": {"senders": ["client-1", "client-3"], "count": 20000, "inflight": 256, "rate": 0, "payload_size": 256}
	}`, a.Addr(), b.Addr()))
	config, err := common.LoadConfig(path, clientapp.Schema)
	if err != nil {
		t.Fatal(err)
	}
	fleet, err := clientapp.New(config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	fleet.Start(ctx)
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		fleet.Stop(stopCtx)
	}()

	// One Request from a chosen Client.
	resp, err := fleet.Ask(ctx, "client-4", []byte("hello"))
	if err != nil || string(resp.Payload) != "hello" {
		t.Fatalf("Ask = %q, %v", resp.Payload, err)
	}

	// The server asks one specific Client and gets its answer.
	if resp, err := a.Ask(ctx, "client-2", []byte("from server")); err != nil || string(resp.Payload) != "from server" {
		t.Fatalf("server Ask = %q, %v", resp.Payload, err)
	}

	// Concurrently: configured senders load both servers while server A
	// pushes load to client-2.
	senders, _, spec, err := fleet.ConfiguredLoad()
	if err != nil {
		t.Fatal(err)
	}
	pushSpec, err := serverapp.ParseLoad([]string{"10000", "128"})
	if err != nil {
		t.Fatal(err)
	}
	pushDone := make(chan common.LoadResult, 1)
	go func() { pushDone <- a.Push(ctx, "client-2", pushSpec) }()
	results, err := fleet.Load(ctx, senders, spec)
	if err != nil {
		t.Fatal(err)
	}
	push := <-pushDone

	for _, name := range senders {
		c := fleet.Metrics(name).Snapshot()
		if results[name].Sent != 20000 || c.OK != 20000 || c.Failed != 0 {
			t.Fatalf("%s: result %+v counts %+v", name, results[name], c)
		}
		t.Logf("%s: 20000 requests in %v (%d/s) %s", name, results[name].Elapsed.Round(time.Millisecond),
			common.PerSecond(results[name].Sent, results[name].Elapsed), fleet.Metrics(name).Latency.Drain())
	}
	if c := a.PushMetrics().Snapshot(); push.Sent != 10000 || c.OK != 10000 || c.Failed != 0 {
		t.Fatalf("push: result %+v counts %+v", push, c)
	}
	if got := fleet.Served("client-2"); got != 10001 { // 10000 pushed + 1 Ask
		t.Fatalf("client-2 served %d, want 10001", got)
	}
	if a.Received()+b.Received() != 40001 { // 2 x 20000 + 1 Ask
		t.Fatalf("servers received %d + %d", a.Received(), b.Received())
	}
	if a.ResponseErrors()+b.ResponseErrors() != 0 {
		t.Fatalf("response errors: %d + %d", a.ResponseErrors(), b.ResponseErrors())
	}
	t.Logf("server push: 10000 requests in %v %s", push.Elapsed.Round(time.Millisecond), a.PushMetrics().Latency.Drain())

	// The load rate is live goconfig data: valid changes apply, invalid ones
	// are rejected by the schema.
	if err := config.Replace("/load/rate", 1000); err != nil {
		t.Fatalf("Replace rate: %v", err)
	}
	if err := config.Replace("/load/rate", -5); err == nil {
		t.Fatal("negative rate accepted")
	}
	start := time.Now()
	paced, err := fleet.Load(ctx, []string{"client-4"}, common.LoadSpec{Count: 200, Inflight: 16, PayloadSize: 16})
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); paced["client-4"].Sent != 200 || elapsed < 150*time.Millisecond {
		t.Fatalf("paced load at 1000/s: %+v in %v (want about 200ms)", paced["client-4"], elapsed)
	}
}

func TestBadConfigRejected(t *testing.T) {
	path := writeConfig(t, "bad.json", `{"listen": "127.0.0.1:0", "session": {"max_outstanding_requests": 100000}}`)
	if _, err := common.LoadConfig(path, serverapp.Schema); err == nil {
		t.Fatal("schema accepted an out-of-range value")
	}
	path = writeConfig(t, "bad-clients.json", `{"servers": [{"name": "a", "address": "x:1"}], "clients": [{"system_id": "c", "server": "missing"}]}`)
	config, err := common.LoadConfig(path, clientapp.Schema)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := clientapp.New(config); err == nil {
		t.Fatal("unknown server accepted")
	}
}
