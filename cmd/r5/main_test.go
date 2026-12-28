package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestLocalScopeRejectsRemoteAndAccidentalMainRuns(t *testing.T) {
	for _, args := range [][]string{
		{"--run-id=x", "--output=artifacts/x", "--address=10.0.0.2:9705"},
		{"--run-id=x", "--output=artifacts/x", "--duration=300s"},
		{"--run-id=x", "--output=artifacts/x", "--role=client", "--rate=100000"},
		{"--run-id=x", "--output=artifacts/x", "--scope=lab-unqualified"},
		{"--run-id=x", "--output=artifacts/x", "--implementation=reference", "--mode=T"},
		{"--output=artifacts/x"},
		{"--run-id=x", "--output=artifacts/x", "--workload=bidirectional", "--rate=999"},
	} {
		if _, err := parse(args); err == nil {
			t.Fatalf("accepted unsafe/incomplete config %v", args)
		}
	}
}

func TestPlannerSelectionCannotSilentlyOverrideWorkload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.json")
	data := `{"plan":{"short_runs":[{"run_id":"planned","version":"reference","mode":"M","sessions":10,"rate_per_second":100000,"measure_seconds":300,"warmup_seconds":60,"drain_limit_seconds":35}],"supplementary":[{"run_id":"mixed","version":"candidate","mode":"T","workload":"mixed","sessions":10,"rate_per_second":100000,"measure_seconds":300,"warmup_seconds":60,"drain_limit_seconds":35}],"durability":{"run_id":"long","version":"candidate","mode":"T","sessions":100,"rate_per_second":100000,"measure_seconds":7200,"warmup_seconds":60,"drain_limit_seconds":35,"idle_before_warmup_seconds":600,"idle_after_drain_seconds":600}}}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, impl, work string
		secs           int
	}{{"planned", "reference", "async", 300}, {"mixed", "candidate", "mixed", 300}, {"long", "candidate", "async", 7200}} {
		o, err := parse([]string{"--run-id=" + tc.id, "--output=artifacts/new", "--scope=lab-unqualified", "--plan=" + path, "--workload=bidirectional", "--rate=1000"})
		if err != nil {
			t.Fatal(err)
		}
		if o.implementation != tc.impl || o.cfg.Workload != tc.work || o.cfg.Duration != time.Duration(tc.secs)*time.Second || o.cfg.Rate != 100000 {
			t.Fatal(o)
		}
	}
	if _, err := parse([]string{"--run-id=missing", "--output=artifacts/new", "--scope=lab-unqualified", "--plan=" + path}); err == nil {
		t.Fatal("unknown run")
	}
}

func TestPlanSecondsValidatedBeforeConversion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.json")
	data := `{"plan":{"short_runs":[{"run_id":"overflow","version":"candidate","mode":"T","sessions":1,"rate_per_second":1000,"measure_seconds":36028797018963969,"warmup_seconds":0,"drain_limit_seconds":1}],"durability":{}}}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := parse([]string{"--run-id=overflow", "--output=artifacts/x", "--plan=" + path}); err == nil {
		t.Fatal("overflowed seconds into a local duration")
	}
}

func TestPlanChangeDuringRunIsPreservedAsAcquisitionError(t *testing.T) {
	root, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(string(root[:len(root)-1]), "artifacts", "r5-plan-change-test-"+strconv.FormatInt(time.Now().UnixNano(), 10))
	t.Cleanup(func() { _ = os.RemoveAll(out) })
	plan := filepath.Join(t.TempDir(), "plan.json")
	if err = os.WriteFile(plan, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	o, err := parse([]string{"--run-id=plan-change", "--output=" + out, "--duration=200ms", "--rate=100", "--recorder-capacity=1024"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := digest(plan)
	if err != nil {
		t.Fatal(err)
	}
	o.plan = plan
	o.planSHA = d["sha256"].(string)
	done := make(chan error, 1)
	go func() { done <- run(context.Background(), o) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err = os.Stat(out); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("capture did not start")
		}
		time.Sleep(time.Millisecond)
	}
	if err = os.Remove(plan); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err == nil {
		t.Fatal("missing plan silently accepted")
	}
	data, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err = json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m["error"] == "" {
		t.Fatal("manifest omitted final metadata error")
	}
	if m["plan"].(map[string]any)["loaded_sha256"] != o.planSHA {
		t.Fatal("consumed plan hash lost")
	}
}

func TestFinishBarrierRequiresFreshControlAndHonorsCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release")
	if _, err := parse([]string{"--run-id=x", "--output=artifacts/x", "--workload=bidirectional", "--finish-barrier=" + path}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitBarrier(ctx, path); err != context.Canceled {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("release"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := waitBarrier(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if _, err := parse([]string{"--run-id=x", "--output=artifacts/x", "--workload=bidirectional", "--finish-barrier=" + path}); err == nil {
		t.Fatal("reused a released barrier")
	}
}

func TestDryCaptureIsExclusiveCompleteAndHonest(t *testing.T) {
	root, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatal(err)
	}
	repo := string(root[:len(root)-1])
	out := filepath.Join(repo, "artifacts", "r5-cli-test-"+strconv.FormatInt(time.Now().UnixNano(), 10))
	t.Cleanup(func() { _ = os.RemoveAll(out) })
	o, err := parse([]string{"--run-id=local-test", "--output=" + out, "--duration=10ms", "--rate=1000", "--recorder-capacity=1024"})
	if err != nil {
		t.Fatal(err)
	}
	if err = run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err = json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m["environment_admitted"] != false || m["generator_120k_qualified"] != false || m["performance_gate"] != "DISABLED" || m["error"] != "" {
		t.Fatal(m)
	}
	rec := m["recorder"].(map[string]any)
	if rec["attempted"] != float64(50) || rec["recorded"] != float64(50) || rec["dropped"] != float64(0) {
		t.Fatal(rec)
	}
	before := append([]byte(nil), data...)
	if err = run(context.Background(), o); err == nil {
		t.Fatal("overwrote prior run")
	}
	data, _ = os.ReadFile(filepath.Join(out, "manifest.json"))
	if string(data) != string(before) {
		t.Fatal("altered existing manifest")
	}
	for name, expected := range m["files"].(map[string]any) {
		actual, err := digest(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range actual {
			if k == "sha256" && v != expected.(map[string]any)[k] {
				t.Fatal("hash differs")
			}
		}
	}
}
