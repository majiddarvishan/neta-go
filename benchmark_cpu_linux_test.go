//go:build linux

package neta

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// benchmarkCPUTime reads process user+system CPU time. Sampled only at the
// start and end of test-only workloads; no production hot-path probes.
func benchmarkCPUTime() (time.Duration, bool) {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return 0, false
	}
	user := time.Duration(usage.Utime.Sec)*time.Second + time.Duration(usage.Utime.Usec)*time.Microsecond
	system := time.Duration(usage.Stime.Sec)*time.Second + time.Duration(usage.Stime.Usec)*time.Microsecond
	return user + system, true
}

// targetProcCounters reads process-wide read/write syscall counts from
// /proc/self/io and voluntary/involuntary context switches from getrusage.
// Test-only, sampled at the start and end of a target-workload window.
func targetProcCounters() (syscr, syscw, vcsw, ivcsw uint64, ok bool) {
	data, err := os.ReadFile("/proc/self/io")
	if err != nil {
		return 0, 0, 0, 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "syscr":
			syscr = parsed
		case "syscw":
			syscw = parsed
		}
	}
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return 0, 0, 0, 0, false
	}
	return syscr, syscw, uint64(usage.Nvcsw), uint64(usage.Nivcsw), true
}
