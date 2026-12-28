//go:build linux

package r5

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestSharedClockEpochMatchesAcrossProcesses(t *testing.T) {
	c, err := NewSharedClock(100 * time.Microsecond)
	if err != nil {
		t.Fatal(err)
	}
	before := c.Now()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSharedClockChild$")
	cmd.Env = append(os.Environ(), "NETA_R5_SHARED_CLOCK_CHILD=1")
	data, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	after := c.Now()
	var child Stamp
	if err = json.Unmarshal(data, &child); err != nil {
		t.Fatal(err, string(data))
	}
	if before.MonoNS > child.MonoNS || child.MonoNS > after.MonoNS || child.MonoNS != child.WallNS {
		t.Fatal(before, child, after)
	}
	target := c.Now().MonoNS + int64(time.Millisecond)
	if err = c.Wait(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if c.Now().MonoNS < target {
		t.Fatal("early deadline")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = c.Wait(ctx, target); err != context.Canceled {
		t.Fatal(err)
	}
}
func TestSharedClockChild(t *testing.T) {
	if os.Getenv("NETA_R5_SHARED_CLOCK_CHILD") != "1" {
		return
	}
	c, err := NewSharedClock(0)
	if err != nil {
		os.Exit(2)
	}
	if err = json.NewEncoder(os.Stdout).Encode(c.Now()); err != nil {
		os.Exit(3)
	}
	os.Exit(0)
}
