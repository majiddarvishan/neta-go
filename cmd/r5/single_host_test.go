package main

import (
	"testing"
	"time"
)

func TestSingleHostScopeRequiresExplicitLoopbackAndBoundedSpin(t *testing.T) {
	base := []string{"--run-id=single-host", "--output=artifacts/single-host-test", "--scope=single-host", "--role=client", "--rate=100000", "--duration=300s"}
	for _, address := range []string{"127.0.0.1:9705", "[::1]:9705"} {
		o, err := parse(append(append([]string(nil), base...), "--address="+address))
		if err != nil {
			t.Fatal(err)
		}
		if o.cfg.Rate != 100000 || o.cfg.Duration != 300*time.Second || o.spinWindow != 100*time.Microsecond {
			t.Fatal(o)
		}
	}
	for _, argument := range []string{"--address=10.0.0.2:9705", "--address=localhost:9705", "--spin-window=-1ns", "--spin-window=1000001ns", "--scope=unknown"} {
		if _, err := parse(append(append([]string(nil), base...), argument)); err == nil {
			t.Fatalf("accepted %s", argument)
		}
	}
	for _, spin := range []string{"0", "1ms"} {
		if _, err := parse(append(append([]string(nil), base...), "--spin-window="+spin)); err != nil {
			t.Fatal(err)
		}
	}
}
