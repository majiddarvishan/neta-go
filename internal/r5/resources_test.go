package r5

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"testing"
	"time"
)

type resourceFailWriter struct{}

func (resourceFailWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestResourceSamplerProducesBoundedPeriodicAndFinalSamples(t *testing.T) {
	var events, resources bytes.Buffer
	rec, err := NewRecorder(&events, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	sampler := StartResources(&resources, NewRealClock(), rec, func() any { return map[string]any{"pending": 0} }, time.Hour)
	if err = sampler.Close(); err != nil {
		t.Fatal(err)
	}
	if err = sampler.Close(); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(resources.Bytes())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0][0] != "mono_ns" || rows[0][13] != "endpoint" {
		t.Fatal(rows)
	}
	if len(rows[1]) != 14 || rows[1][12] == "" || rows[1][13] != "{\"pending\":0}" {
		t.Fatal(rows[1])
	}
}

func TestResourceSamplerPropagatesWriteAndSnapshotErrors(t *testing.T) {
	rec, err := NewRecorder(io.Discard, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()
	sampler := StartResources(resourceFailWriter{}, NewRealClock(), rec, func() any { return nil }, time.Hour)
	if err = sampler.Close(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	sampler = StartResources(io.Discard, NewRealClock(), rec, func() any { return make(chan struct{}) }, time.Hour)
	if err = sampler.Close(); err == nil {
		t.Fatal("ignored invalid snapshot")
	}
}
