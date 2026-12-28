package r5

import (
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"testing"
	"time"
)

func TestOptimizedPayloadMatchesOriginalEverySeed(t *testing.T) {
	token := RunToken("byte-parity")
	for _, tc := range []Identity{
		{ID: 0, Session: 0, Phase: 1, Direction: 0},
		{ID: 256, Session: 99, Phase: 2, Direction: 1},
		{ID: 1 << 32, Session: 17, Phase: 2, Direction: 0},
		{ID: ^uint64(0) - 255, Session: 77, Phase: 1, Direction: 1},
	} {
		var seen [256]bool
		for n := uint64(0); n < 256; n++ {
			id := tc
			id.ID += n
			id.PlanNS = int64(n * 12345)
			seen[byte(id.ID+uint64(id.Session)*17+uint64(id.Phase)*31+uint64(id.Direction)*47)] = true
			var expected [PayloadSize]byte
			copy(expected[:8], "NETAR5P1")
			copy(expected[8:24], token[:])
			binary.LittleEndian.PutUint64(expected[24:32], id.ID)
			binary.LittleEndian.PutUint32(expected[32:36], id.Session)
			expected[36], expected[37] = id.Phase, id.Direction
			binary.LittleEndian.PutUint64(expected[40:48], uint64(id.PlanNS))
			binary.LittleEndian.PutUint32(expected[48:52], crc32.ChecksumIEEE(expected[:48]))
			for i := 52; i < PayloadSize; i++ {
				expected[i] = byte(uint64(i) + id.ID + uint64(id.Session)*17 + uint64(id.Phase)*31 + uint64(id.Direction)*47)
			}
			if got := EncodePayload(token, id); got != expected {
				t.Fatalf("pattern mismatch for %+v", id)
			}
		}
		for seed, covered := range seen {
			if !covered {
				t.Fatalf("missing body seed %d for %+v", seed, tc)
			}
		}
	}
}

func TestPacingWaitPreservesDeadlinesAndCancellation(t *testing.T) {
	for _, spin := range []time.Duration{0, 100 * time.Microsecond} {
		t.Run(spin.String(), func(t *testing.T) {
			c := NewRealClockWithSpin(spin)
			target := c.Now().MonoNS + int64(2*time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := c.Wait(ctx, target); err != nil {
				t.Fatal(err)
			}
			if c.Now().MonoNS < target {
				t.Fatal("returned before planned deadline")
			}
			canceled, stop := context.WithCancel(context.Background())
			stop()
			if err := c.Wait(canceled, target-1); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if err := c.Wait(canceled, c.Now().MonoNS+int64(time.Hour)); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if err := c.Wait(context.Background(), c.Now().MonoNS-1); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPacingSpinObservesConcurrentCancellation(t *testing.T) {
	c := NewRealClockWithSpin(time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Wait(ctx, c.Now().MonoNS+int64(time.Second)) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("spin ignored cancellation")
	}
}
