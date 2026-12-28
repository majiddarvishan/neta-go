//go:build !linux

package r5

import (
	"errors"
	"time"
)

func NewSharedClock(time.Duration) (Clock, error) {
	return nil, errors.New("same-host CLOCK_MONOTONIC capture requires Linux")
}
