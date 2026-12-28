package phase6_test

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	neta "github.com/majiddarvishan/neta-go"
	legacy "github.com/majiddarvishan/neta-go/internal/core"
)

// The capture runner verifies every internal/core file against immutable
// v1.3.0 before running these tests. This import is a test peer, not a public
// compatibility shim. Production continues to expose only the Go-first API.
func TestPhase6CandidateClientReferenceServer(t *testing.T) {
	for _, version := range []neta.ProtocolVersion{neta.ProtocolV1, neta.ProtocolV2} {
		for _, direction := range []string{"uni", "bi"} {
			t.Run(fmt.Sprintf("V%d/%s", version, direction), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				problems := make(chan error, 16)
				bound := make(chan string, 1)
				var server *legacy.Server
				var err error
				server, err = legacy.NewServer(legacy.WithServerListenAddress("127.0.0.1:0"), legacy.WithServerSessionOptions(legacy.WithProtocolVersion(legacy.ProtocolVersion(version)), legacy.WithEnquireLinkIdleInterval(0)), legacy.WithServerOnBoundHandler(func(id string) { bound <- id }), legacy.WithServerOnRequestHandler(func(_ string, req legacy.Request) {
					if err := server.SendResponse(req, req.Payload, legacy.StatusOK); err != nil {
						problems <- err
					}
				}))
				if err != nil {
					t.Fatal(err)
				}
				if err := server.Start(); err != nil {
					t.Fatal(err)
				}
				idle := time.Duration(0)
				cfg := neta.ClientConfig{Address: server.Addr().String(), SystemID: "candidate-client", Version: version, BindType: neta.BindUniDirectional, Session: neta.SessionConfig{EnquireIdle: &idle}}
				if direction == "bi" {
					cfg.BindType = neta.BindBiDirectional
					cfg.Handlers.OnRequest = func(req neta.IncomingRequest) {
						if err := req.Reply(req.Payload, neta.StatusOK); err != nil {
							problems <- err
						}
					}
				}
				client, err := neta.NewClient(cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					stop, abort := context.WithTimeout(context.Background(), 5*time.Second)
					defer abort()
					if err := client.Stop(stop); err != nil {
						t.Error(err)
					}
					if err := server.Stop(stop); err != nil {
						t.Error(err)
					}
					if err := client.WaitCallbacks(stop); err != nil {
						t.Error(err)
					}
					if err := server.WaitCallbacks(stop); err != nil {
						t.Error(err)
					}
					select {
					case err := <-problems:
						t.Error(err)
					default:
					}
				})
				if err := client.Connect(ctx); err != nil {
					t.Fatal(err)
				}
				id := receive(t, bound)
				payload := bytes.Repeat([]byte{0, 0x71, 0xff, 0x33}, 256)
				response, err := client.Request(ctx, payload, neta.WithMaxResponseBytes(1024))
				if err != nil || !bytes.Equal(response.Payload, payload) {
					t.Fatalf("candidate Sync: %v", err)
				}
				done := make(chan error, 1)
				if err := client.RequestAsync(ctx, payload, func(resp neta.Response, err error) {
					if err == nil && !bytes.Equal(resp.Payload, payload) {
						err = fmt.Errorf("mismatched Async response")
					}
					done <- err
				}, neta.WithMaxResponseBytes(1024)); err != nil {
					t.Fatal(err)
				}
				if err := receive(t, done); err != nil {
					t.Fatal(err)
				}
				if err := client.SendOneWay([]byte("one-way")); err != nil {
					t.Fatal(err)
				}
				// The reference answers this Stream as well; one-way admission creates no
				// completion responsibility in the candidate. A later Sync is a wire barrier.
				if _, err := client.Request(ctx, []byte("barrier")); err != nil {
					t.Fatal(err)
				}
				if direction == "bi" {
					response, err := server.Request(ctx, id, []byte("reference-push"))
					if err != nil || string(response.Payload) != "reference-push" {
						t.Fatalf("reference push: %v", err)
					}
				}
			})
		}
	}
}

func TestPhase6ReferenceClientCandidateServer(t *testing.T) {
	for _, version := range []neta.ProtocolVersion{neta.ProtocolV1, neta.ProtocolV2} {
		for _, direction := range []string{"uni", "bi"} {
			t.Run(fmt.Sprintf("V%d/%s", version, direction), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				problems := make(chan error, 16)
				bound := make(chan neta.Connection, 1)
				idle := time.Duration(0)
				server, err := neta.NewServer(neta.ServerConfig{ListenAddress: "127.0.0.1:0", Versions: []neta.ProtocolVersion{version}, Session: neta.SessionConfig{EnquireIdle: &idle}, Handlers: neta.Handlers{OnBound: func(c neta.Connection) { bound <- c }, OnRequest: func(req neta.IncomingRequest) {
					if err := req.Reply(req.Payload, neta.StatusOK); err != nil {
						problems <- err
					}
				}}})
				if err != nil {
					t.Fatal(err)
				}
				if err := server.Start(); err != nil {
					t.Fatal(err)
				}
				bind := legacy.BindTypeUniDirectional
				if direction == "bi" {
					bind = legacy.BindTypeBiDirectional
				}
				options := []legacy.ClientOption{legacy.WithClientAddress(server.Addr().String()), legacy.WithClientSystemID("reference-client"), legacy.WithClientBindType(bind), legacy.WithClientSessionOptions(legacy.WithProtocolVersion(legacy.ProtocolVersion(version)), legacy.WithEnquireLinkIdleInterval(0))}
				if direction == "bi" {
					options = append(options, legacy.WithClientOnRequestHandler(func(session *legacy.Session, req legacy.Request) {
						if err := session.SendResponse(req.Sequence, req.Payload, legacy.StatusOK); err != nil {
							problems <- err
						}
					}))
				}
				client, err := legacy.NewClient(options...)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					stop, abort := context.WithTimeout(context.Background(), 5*time.Second)
					defer abort()
					if err := client.Stop(stop); err != nil {
						t.Error(err)
					}
					if err := server.Stop(stop); err != nil {
						t.Error(err)
					}
					if err := client.WaitCallbacks(stop); err != nil {
						t.Error(err)
					}
					if err := server.WaitCallbacks(stop); err != nil {
						t.Error(err)
					}
					select {
					case err := <-problems:
						t.Error(err)
					default:
					}
				})
				if err := client.Connect(ctx); err != nil {
					t.Fatal(err)
				}
				conn := receive(t, bound)
				response, err := client.Request(ctx, []byte("legacy-sync"))
				if err != nil || string(response.Payload) != "legacy-sync" {
					t.Fatalf("reference Sync: %v", err)
				}
				done := make(chan error, 1)
				if _, err := client.SendRequest([]byte("legacy-async"), func(resp legacy.Response, err error) {
					if err == nil && string(resp.Payload) != "legacy-async" {
						err = fmt.Errorf("mismatched reference response")
					}
					done <- err
				}); err != nil {
					t.Fatal(err)
				}
				if err := receive(t, done); err != nil {
					t.Fatal(err)
				}
				if _, err := client.SendNoWait([]byte("legacy-one-way")); err != nil {
					t.Fatal(err)
				}
				if _, err := client.Request(ctx, []byte("barrier")); err != nil {
					t.Fatal(err)
				}
				if direction == "bi" {
					response, err := conn.Request(ctx, []byte("candidate-push"), neta.WithMaxResponseBytes(64))
					if err != nil || string(response.Payload) != "candidate-push" {
						t.Fatalf("candidate push: %v", err)
					}
				}
			})
		}
	}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("public migration operation timed out")
		var zero T
		return zero
	}
}
