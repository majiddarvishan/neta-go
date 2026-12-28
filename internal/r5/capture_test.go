package r5

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"
)

func TestGeneratorTCPTraceReconcilesBothVersionsAndDirections(t *testing.T) {
	for _, tc := range []struct {
		implementation, mode, workload string
		bidirectional                  bool
	}{{"candidate", "T", "async", false}, {"candidate", "M", "mixed", false}, {"reference", "M", "async", false}, {"candidate", "T", "async", true}} {
		t.Run(fmt.Sprintf("%s-%s-%s-bi%v", tc.implementation, tc.mode, tc.workload, tc.bidirectional), func(t *testing.T) {
			c := testConfig()
			c.RunID = t.Name()
			c.Sessions = 10
			c.Rate = 200
			c.Duration = 100 * time.Millisecond
			c.Warmup = 10 * time.Millisecond
			c.Drain = time.Second
			c.Workload = tc.workload
			c.Mode = tc.mode
			c.SyncWorkers = 8
			c.Queue = 32
			var a, b bytes.Buffer
			ar, err := NewRecorder(&a, 4096)
			if err != nil {
				t.Fatal(err)
			}
			defer ar.Close()
			br, err := NewRecorder(&b, 4096)
			if err != nil {
				t.Fatal(err)
			}
			defer br.Close()
			ga, err := NewGenerator(c, NewRealClock(), ar)
			if err != nil {
				t.Fatal(err)
			}
			serverC := c
			if tc.bidirectional {
				serverC.Direction = 1
			}
			gb, err := NewGenerator(serverC, NewRealClock(), br)
			if err != nil {
				t.Fatal(err)
			}
			server, err := NewServerEndpoint(EndpointConfig{Implementation: tc.implementation, Mode: tc.mode, Address: "127.0.0.1:0", Sessions: c.Sessions, Hooks: Hooks{Request: gb.Handle, Close: gb.Disconnect}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = server.Stop(ctx)
				_ = server.WaitCallbacks(ctx)
			})
			clients, err := NewClientEndpoint(EndpointConfig{Implementation: tc.implementation, Mode: tc.mode, Address: server.Address(), Sessions: c.Sessions, Hooks: Hooks{Request: ga.Handle, Close: ga.Disconnect}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = clients.Stop(ctx)
				_ = clients.WaitCallbacks(ctx)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err = clients.Ready(ctx); err != nil {
				t.Fatal(err)
			}
			if err = server.Ready(ctx); err != nil {
				t.Fatal(err)
			}
			result := make(chan error, 1)
			if tc.bidirectional {
				go func() { result <- gb.Run(ctx, server) }()
			}
			if err = ga.Run(ctx, clients); err != nil {
				t.Fatal(err)
			}
			if tc.bidirectional {
				if err = <-result; err != nil {
					t.Fatal(err)
				}
			}
			for _, g := range []*Generator{ga, gb} {
				for _, phase := range g.Summaries() {
					if phase.Planned != phase.UniqueSuccess || phase.Unoffered != 0 || phase.DirectRejects != 0 || phase.Pending != 0 {
						t.Fatal(phase)
					}
				}
				g.ExpectClose()
			}
			if err = clients.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			if err = server.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			if err = clients.WaitCallbacks(ctx); err != nil {
				t.Fatal(err)
			}
			if err = server.WaitCallbacks(ctx); err != nil {
				t.Fatal(err)
			}
			ae := readEvents(t, ga, &a)
			be := readEvents(t, gb, &b)
			counts := map[uint8]map[Kind]int{}
			for _, e := range append(ae, be...) {
				if e.Kind == KindDisconnect {
					continue
				}
				if e.Result != ResultOK {
					t.Fatalf("unexpected result %+v", e)
				}
				if counts[e.Phase] == nil {
					counts[e.Phase] = map[Kind]int{}
				}
				counts[e.Phase][e.Kind]++
			}
			multiplier := 1
			if tc.bidirectional {
				multiplier = 2
			}
			for phase, planned := range map[uint8]int{PhaseWarmup: 2, PhaseMeasure: 20} {
				for kind := KindOffer; kind <= KindCompletion; kind++ {
					if counts[phase][kind] != multiplier*planned {
						t.Fatalf("phase%d kind%d=%d expected%d", phase, kind, counts[phase][kind], multiplier*planned)
					}
				}
			}
			if ar.Stats().Dropped != 0 || br.Stats().Dropped != 0 {
				t.Fatal("trace loss")
			}
		})
	}
}
