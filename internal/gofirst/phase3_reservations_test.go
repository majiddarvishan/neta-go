package gofirst

import (
	"context"
	"errors"
	"testing"
)

func TestPhase3PendingAsyncAndResponseCapacityRollback(t *testing.T) {
	for _, role := range []string{"client", "server"} {
		for _, scope := range []string{"session", "owner"} {
			for _, resource := range []string{"pending", "async", "response-bytes"} {
				t.Run(role+"/"+scope+"/"+resource, func(t *testing.T) {
					session := SessionConfig{Pending: 8, AsyncSlots: 8, ResponseBytes: 256}
					owner := OwnerLimits{Pending: 16, AsyncSlots: 16, ResponseBytes: 512}
					switch resource {
					case "pending":
						if scope == "session" {
							session.Pending = 1
						} else {
							owner.Pending = 1
						}
					case "async":
						if scope == "session" {
							session.AsyncSlots = 1
						} else {
							owner.AsyncSlots = 1
						}
					case "response-bytes":
						if scope == "session" {
							session.ResponseBytes = 26
						} else {
							owner.ResponseBytes = 26
						}
					}
					_, _, r, conn, unblock := phase3OutputPair(t, role, session, owner)
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					results := make(chan requestResult, 2)
					done := func(response Response, err error) { results <- requestResult{response, err} }
					if err := conn.RequestAsync(ctx, []byte("next"), done, WithMaxResponseBytes(16)); err != nil {
						t.Fatal(err)
					}
					before := conn.Stats()
					if before.Pending != 1 || before.AsyncSlots != 1 || before.ResponseBytes != 26 {
						t.Fatalf("wrong initial reservation: %+v", before)
					}
					err := conn.RequestAsync(context.Background(), []byte("fail"), done, WithMaxResponseBytes(16))
					var requestError *RequestError
					if !errors.As(err, &requestError) || requestError.SendState != NotSent || !errors.Is(err, ErrCapacity) {
						t.Fatalf("capacity rejection: %v", err)
					}
					// Sync consumes no AsyncSlots, so only check Sync rejection for the two
					// resources shared by Sync/Async. Full AsyncSlots must not reject one-way.
					if resource != "async" {
						_, err = conn.Request(context.Background(), []byte("fail"), WithMaxResponseBytes(16))
						if !errors.As(err, &requestError) || requestError.SendState != NotSent || !errors.Is(err, ErrCapacity) {
							t.Fatalf("Sync rejection: %v", err)
						}
					}
					after := conn.Stats()
					if before.Pending != after.Pending || before.AsyncSlots != after.AsyncSlots || before.ResponseBytes != after.ResponseBytes || before.OutboundQueueBytes != after.OutboundQueueBytes || before.ApplicationBytes != after.ApplicationBytes {
						t.Fatalf("failed reservation leaked: before=%+v after=%+v", before, after)
					}
					if err := conn.SendOneWay([]byte("free")); err != nil {
						t.Fatalf("one-way incorrectly needed result capacity: %v", err)
					}
					if stats := conn.Stats(); stats.Pending != 1 || stats.AsyncSlots != 1 || stats.ResponseBytes != 26 {
						t.Fatalf("one-way reserved result capacity: %+v", stats)
					}
					cancel()
					result := phase2Receive(t, results)
					if !errors.As(result.err, &requestError) || requestError.SendState != NotSent || !errors.Is(result.err, context.Canceled) {
						t.Fatalf("queued cancellation: %v", result.err)
					}
					phase2AwaitRegistry(t, r, func() bool {
						return r.messages.used.Pending == 0 && r.messages.used.AsyncSlots == 0 && r.messages.used.ResponseBytes == 0
					})
					unblock()
					if err := conn.RequestAsync(context.Background(), []byte("live"), done, WithMaxResponseBytes(16)); err != nil {
						t.Fatalf("result budget not recovered: %v", err)
					}
					result = phase2Receive(t, results)
					if result.err != nil || string(result.response.Payload) != "live" {
						t.Fatalf("fresh result: %+v", result)
					}
					phase2AwaitRegistry(t, r, func() bool {
						s := r.messages.used
						return s.Pending == 0 && s.AsyncSlots == 0 && s.ResponseBytes == 0 && s.ApplicationBytes == 0
					})
					phase3AssertNoCredits(t, conn.Stats())
					phase3AssertNoCredits(t, ownerStats(r))
					select {
					case duplicate := <-results:
						t.Fatalf("extra callback: %+v", duplicate)
					default:
					}
				})
			}
		}
	}
}
