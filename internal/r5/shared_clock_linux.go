//go:build linux

package r5

import (
	"context"
	"fmt"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

type sharedClock struct {
	spin   time.Duration
	failed atomic.Uint32
}

// NewSharedClock uses one kernel monotonic epoch across processes on the same
// boot. Both Stamp fields intentionally carry that domain, not Unix time.
func NewSharedClock(spin time.Duration) (Clock, error) {
	c := &sharedClock{spin: spin}
	if c.readNS() < 0 {
		return nil, c.Err()
	}
	return c, nil
}
func (c *sharedClock) readNS() int64 {
	var ts syscall.Timespec
	_, _, errno := syscall.Syscall(syscall.SYS_CLOCK_GETTIME, 1, uintptr(unsafe.Pointer(&ts)), 0)
	if errno != 0 {
		c.failed.CompareAndSwap(0, uint32(errno))
		return -1
	}
	return ts.Nano()
}
func (c *sharedClock) Now() Stamp { n := c.readNS(); return Stamp{MonoNS: n, WallNS: n} }
func (c *sharedClock) Err() error {
	if e := c.failed.Load(); e != 0 {
		return fmt.Errorf("CLOCK_MONOTONIC: %w", syscall.Errno(e))
	}
	return nil
}
func (c *sharedClock) Wait(ctx context.Context, target int64) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		now := c.readNS()
		if now < 0 {
			return c.Err()
		}
		wait := time.Duration(target - now)
		if wait <= 0 {
			return nil
		}
		if wait <= c.spin {
			continue
		}
		timer := time.NewTimer(wait - c.spin)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
