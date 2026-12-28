package r5

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"runtime"
	"sort"
	"testing"
	"time"
)

// This opt-in diagnostic deliberately has no timing assertions: a shared host's
// jitter is evidence to report, not a flaky correctness-test oracle.
func TestPacingDiagnostic(t *testing.T) {
	if os.Getenv("NETA_R5_PACING_PROBE") != "1" {
		t.Skip("opt-in local diagnostic")
	}
	const rate = 120000
	const count = 120000
	for _, method := range []string{"clock-only", "payload-only", "recorder-only", "generator-echo"} {
		t.Run(method, func(t *testing.T) {
			clock := NewRealClock()
			lags := make([]int64, 0, count)
			start := clock.Now().MonoNS
			var recorded RecorderStats
			switch method {
			case "clock-only":
				for k := int64(0); k < count; k++ {
					target := start + k*int64(time.Second)/rate
					if err := clock.Wait(context.Background(), target); err != nil {
						t.Fatal(err)
					}
					lags = append(lags, clock.Now().MonoNS-target)
				}
			case "payload-only":
				token := RunToken("probe")
				for k := int64(0); k < count; k++ {
					id := Identity{ID: uint64(k), Session: uint32(k % 10), Phase: 2, PlanNS: k}
					p := EncodePayload(token, id)
					if _, err := DecodePayload(token, p[:], 10); err != nil {
						t.Fatal(err)
					}
				}
			case "recorder-only":
				writer := bufio.NewWriterSize(io.Discard, 1<<20)
				r, err := NewRecorder(writer, 65536)
				if err != nil {
					t.Fatal(err)
				}
				for k := int64(0); k < count*5; k++ {
					r.Try(Event{ID: uint64(k), Phase: 2, Kind: KindOffer})
				}
				if err = r.Close(); err != nil {
					t.Fatal(err)
				}
				recorded = r.Stats()
			case "generator-echo":
				c := Config{RunID: "probe", Sessions: 10, Rate: rate, Duration: time.Second, Drain: time.Second, Mode: "T", Workload: "async", SyncWorkers: 1, Queue: 1}
				writer := bufio.NewWriterSize(io.Discard, 1<<20)
				rec, err := NewRecorder(writer, 65536)
				if err != nil {
					t.Fatal(err)
				}
				g, err := NewGenerator(c, clock, rec)
				if err != nil {
					t.Fatal(err)
				}
				sender := funcSender{async: func(_ context.Context, _ uint32, p []byte, done func(Reply)) (Meta, error) {
					id, err := DecodePayload(g.Token(), p, 10)
					if err != nil {
						return Meta{}, err
					}
					lags = append(lags, clock.Now().MonoNS-id.PlanNS)
					g.Handle(Meta{}, p, func(reply []byte) error { done(Reply{Payload: reply}); return nil })
					return Meta{}, nil
				}}
				if err = g.Run(context.Background(), sender); err != nil {
					t.Fatal(err)
				}
				if err = rec.Close(); err != nil {
					t.Fatal(err)
				}
				recorded = rec.Stats()
			}
			elapsed := clock.Now().MonoNS - start
			sort.Slice(lags, func(i, j int) bool { return lags[i] < lags[j] })
			report := map[string]any{"case": method, "gomaxprocs": runtime.GOMAXPROCS(0), "operations": count, "elapsed_ns": elapsed, "recorder": recorded}
			if len(lags) > 0 {
				report["lag_p50_ns"] = lags[(len(lags)+1)/2-1]
				report["lag_p99_ns"] = lags[(len(lags)*99+99)/100-1]
				report["lag_max_ns"] = lags[len(lags)-1]
			}
			data, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			t.Log(string(data))
		})
	}
}
