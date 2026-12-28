package r5

import (
	"encoding/csv"
	"encoding/json"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Resources keeps runtime and observer costs combined, rather than attributing
// process allocation/CPU to the library alone. Missing OS readings stay blank.
type Resources struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
	err  error
}

func StartResources(writer io.Writer, clock Clock, recorder *Recorder, snapshot func() any, interval time.Duration) *Resources {
	r := &Resources{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(r.done)
		w := csv.NewWriter(writer)
		r.err = w.Write([]string{"mono_ns", "wall_ns", "user_ns", "system_ns", "rss_bytes", "heap_alloc", "heap_sys", "total_alloc", "mallocs", "num_gc", "pause_total_ns", "goroutines", "recorder", "endpoint"})
		sample := func() {
			if r.err != nil {
				return
			}
			stamp := clock.Now()
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			var usage syscall.Rusage
			user, system := "", ""
			if syscall.Getrusage(syscall.RUSAGE_SELF, &usage) == nil {
				user = strconv.FormatInt(usage.Utime.Sec*1e9+usage.Utime.Usec*1e3, 10)
				system = strconv.FormatInt(usage.Stime.Sec*1e9+usage.Stime.Usec*1e3, 10)
			}
			rss := ""
			if data, e := os.ReadFile("/proc/self/statm"); e == nil {
				fields := strings.Fields(string(data))
				if len(fields) > 1 {
					if pages, e := strconv.ParseUint(fields[1], 10, 64); e == nil {
						rss = strconv.FormatUint(pages*uint64(os.Getpagesize()), 10)
					}
				}
			}
			a, _ := json.Marshal(recorder.Stats())
			b, err := json.Marshal(snapshot())
			if err != nil {
				r.err = err
				return
			}
			r.err = w.Write([]string{strconv.FormatInt(stamp.MonoNS, 10), strconv.FormatInt(stamp.WallNS, 10), user, system, rss, strconv.FormatUint(m.HeapAlloc, 10), strconv.FormatUint(m.HeapSys, 10), strconv.FormatUint(m.TotalAlloc, 10), strconv.FormatUint(m.Mallocs, 10), strconv.FormatUint(uint64(m.NumGC), 10), strconv.FormatUint(m.PauseTotalNs, 10), strconv.Itoa(runtime.NumGoroutine()), string(a), string(b)})
			w.Flush()
			if e := w.Error(); e != nil {
				r.err = e
			}
		}
		sample()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				sample()
			case <-r.stop:
				sample()
				return
			}
		}
	}()
	return r
}
func (r *Resources) Close() error { r.once.Do(func() { close(r.stop) }); <-r.done; return r.err }

func (g *Generator) ExpectClose() { g.closing.Store(true) }
