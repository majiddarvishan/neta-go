package common

import (
	"fmt"
	"math/bits"
	"sync/atomic"
	"time"
)

// Histogram is a lock-free latency histogram: log2 buckets with 8 linear
// sub-buckets each (about 12% resolution). Record is two atomic adds, so many
// completion workers can record without contending on a lock.
type Histogram struct {
	buckets [496]atomic.Uint64
	max     atomic.Uint64
}

func bucketOf(v uint64) int {
	if v < 8 {
		return int(v)
	}
	n := bits.Len64(v)
	return (n-3)*8 + int((v>>(n-4))&7)
}

func bucketValue(i int) uint64 {
	if i < 8 {
		return uint64(i)
	}
	n, sub := i/8+3, uint64(i%8)
	return (8 + sub) << (n - 4)
}

// Record adds one latency sample.
func (h *Histogram) Record(d time.Duration) {
	v := uint64(d)
	if d < 0 {
		v = 0
	}
	h.buckets[bucketOf(v)].Add(1)
	for {
		m := h.max.Load()
		if v <= m || h.max.CompareAndSwap(m, v) {
			return
		}
	}
}

// LatencySummary holds percentiles of one reporting interval.
type LatencySummary struct {
	Count               uint64
	P50, P99, P999, Max time.Duration
}

func (s LatencySummary) String() string {
	if s.Count == 0 {
		return "-"
	}
	return fmt.Sprintf("p50=%v p99=%v p99.9=%v max=%v", round(s.P50), round(s.P99), round(s.P999), round(s.Max))
}

func round(d time.Duration) time.Duration {
	if d > time.Millisecond {
		return d.Round(10 * time.Microsecond)
	}
	return d.Round(time.Microsecond)
}

// Drain returns the summary since the previous Drain and resets the histogram.
func (h *Histogram) Drain() LatencySummary {
	var counts [496]uint64
	var total uint64
	for i := range h.buckets {
		counts[i] = h.buckets[i].Swap(0)
		total += counts[i]
	}
	s := LatencySummary{Count: total, Max: time.Duration(h.max.Swap(0))}
	if total == 0 {
		return s
	}
	quantile := func(q float64) time.Duration {
		rank := uint64(q * float64(total))
		var seen uint64
		for i, c := range counts {
			seen += c
			if seen > rank {
				return time.Duration(bucketValue(i))
			}
		}
		return s.Max
	}
	s.P50, s.P99, s.P999 = quantile(0.50), quantile(0.99), quantile(0.999)
	return s
}

// Metrics counts the outcome of outgoing Requests.
type Metrics struct {
	Sent         atomic.Uint64 // admitted by the library
	OK           atomic.Uint64 // Response received
	Failed       atomic.Uint64 // Completion with an error (timeout, close, ...)
	Rejected     atomic.Uint64 // not admitted, other than backpressure
	Backpressure atomic.Uint64 // ErrQueueFull / ErrCapacity: retried after a short pause
	Latency      Histogram
}

// Counts is a plain snapshot of Metrics counters.
type Counts struct{ Sent, OK, Failed, Rejected, Backpressure uint64 }

// Snapshot returns the current counter values.
func (m *Metrics) Snapshot() Counts {
	return Counts{m.Sent.Load(), m.OK.Load(), m.Failed.Load(), m.Rejected.Load(), m.Backpressure.Load()}
}

// Sub returns c - prev.
func (c Counts) Sub(prev Counts) Counts {
	return Counts{c.Sent - prev.Sent, c.OK - prev.OK, c.Failed - prev.Failed, c.Rejected - prev.Rejected, c.Backpressure - prev.Backpressure}
}

// PerSecond converts a count over interval into a rate.
func PerSecond(n uint64, interval time.Duration) uint64 {
	if interval <= 0 {
		return 0
	}
	return uint64(float64(n) / interval.Seconds())
}
