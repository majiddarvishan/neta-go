#!/usr/bin/env bash
# REV-P08: long correctness + performance campaign for a dedicated server.
#
# Compares the current checkout with a baseline ref (default v1.0.0) on the
# same host, collects profiles and a memory soak, and packs everything into ONE
# archive to hand back for analysis. Results are advisory evidence only: they
# do not approve an SLA/baseline or enable the Performance Gate.
#
# Usage (from the repository root):
#   bash scripts/campaign/rev_server_campaign.sh
#
# Tunables (environment variables):
#   NETA_CAMPAIGN_CPUS       -cpu list            (default: 1,2,4,8,16 capped at nproc)
#   NETA_CAMPAIGN_COUNT      runs per benchmark   (default: 6)
#   NETA_CAMPAIGN_BENCHTIME  -benchtime           (default: 1s)
#   NETA_CAMPAIGN_BASELINE   baseline git ref     (default: v1.0.0; "none" skips it)
#   NETA_CAMPAIGN_RACE_COUNT race test repeats    (default: 3)
#   NETA_CAMPAIGN_SOAK       memory soak seconds  (default: 600, range 300..1800; 0 skips)
#   NETA_CAMPAIGN_OUT        output directory     (default: artifacts/rev-campaign)
#
# Each step records its exit code; a failing step does not stop the campaign.
set -Euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT_DIR"
GO_BIN="${GO:-go}"
command -v "$GO_BIN" >/dev/null 2>&1 || { echo "ERROR: Go not found: $GO_BIN" >&2; exit 127; }
command -v git >/dev/null 2>&1 || { echo "ERROR: git not found" >&2; exit 127; }

NPROC="$(getconf _NPROCESSORS_ONLN 2>/dev/null || nproc)"
default_cpus() {
    local list="" c
    for c in 1 2 4 8 16 32; do
        if (( c <= NPROC )); then list="${list:+$list,}$c"; fi
    done
    echo "$list"
}
CPUS="${NETA_CAMPAIGN_CPUS:-$(default_cpus)}"
MAX_CPU="${CPUS##*,}"
COUNT="${NETA_CAMPAIGN_COUNT:-6}"
BENCHTIME="${NETA_CAMPAIGN_BENCHTIME:-1s}"
BASELINE="${NETA_CAMPAIGN_BASELINE:-v1.0.0}"
RACE_COUNT="${NETA_CAMPAIGN_RACE_COUNT:-3}"
SOAK_SECONDS="${NETA_CAMPAIGN_SOAK:-600}"
# The soak test reads NETA_SOAK_SECONDS itself; keep it out of the other steps.
unset NETA_SOAK_SECONDS
OUT_BASE="${NETA_CAMPAIGN_OUT:-$ROOT_DIR/artifacts/rev-campaign}"

STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
SHA="$(git rev-parse --short=12 HEAD)"
NAME="neta-rev-campaign-$STAMP-$SHA"
RUN_DIR="$OUT_BASE/$NAME"
mkdir -p "$RUN_DIR"
SUMMARY="$RUN_DIR/summary.txt"
exec > >(tee -a "$RUN_DIR/campaign.log") 2>&1

# Benchmarks compared against the baseline (names exist in both refs).
COMPARE_BENCH='^Benchmark(RequestResponse|SendNoWait|ScaleSessions|CallbackConcurrency|QueueFullAdmission)$'
# Benchmarks that exist only on the REV runtime.
NEW_BENCH='^Benchmark(LargeSendNoWaitCopyVsOwned|PendingDeadlineDetection)$'

declare -a STEP_RESULTS=()
step() {
    local label="$1" log="$2"; shift 2
    local started rc
    started="$(date +%s)"
    echo
    echo "========== $label =========="
    echo "\$ $*"
    "$@" > >(tee "$RUN_DIR/$log") 2>&1
    rc=$?
    local secs=$(( $(date +%s) - started ))
    STEP_RESULTS+=("$(printf '%-48s rc=%-3s %6ss  %s' "$label" "$rc" "$secs" "$log")")
    return 0
}

BASE_DIR=""
cleanup() {
    if [[ -n "$BASE_DIR" && -d "$BASE_DIR" ]]; then
        git worktree remove --force "$BASE_DIR" >/dev/null 2>&1 || rm -rf "$BASE_DIR"
    fi
}

finish() {
    cleanup
    {
        echo "neta-go REV server campaign — ADVISORY EVIDENCE ONLY (no SLA/baseline)"
        echo "source_sha=$(git rev-parse HEAD)"
        echo "branch=$(git branch --show-current)"
        echo "baseline=$BASELINE"
        echo "cpus=$CPUS count=$COUNT benchtime=$BENCHTIME race_count=$RACE_COUNT soak_seconds=$SOAK_SECONDS"
        echo "finished_utc=$(date -u +%FT%TZ)"
        echo
        echo "Steps (rc=0 means success):"
        printf '%s\n' "${STEP_RESULTS[@]}"
    } > "$SUMMARY"
    cat "$SUMMARY"
    local archive="$OUT_BASE/$NAME.tar.gz"
    tar -C "$OUT_BASE" -czf "$archive" "$NAME"
    echo
    echo "=============================================================="
    echo "RESULT FILE (send this one file back): $archive"
    echo "size: $(du -h "$archive" | cut -f1)"
    echo "=============================================================="
}
trap finish EXIT

estimate() {
    local ncpu=$(( $(tr -cd ',' <<<"$CPUS" | wc -c) + 1 ))
    local refs=1; [[ "$BASELINE" != none ]] && refs=2
    # ~60 comparable sub-benchmarks, ~1.5x benchtime wall each (rough).
    local bt="${BENCHTIME%s}"; [[ "$bt" =~ ^[0-9.]+$ ]] || bt=1
    awk -v n="$ncpu" -v c="$COUNT" -v r="$refs" -v b="$bt" -v s="$SOAK_SECONDS" \
        'BEGIN { printf "%.0f", (60*n*c*r*b*1.5 + s + 900) / 60 }'
}

echo "neta-go REV campaign: $NAME"
echo "cpus=$CPUS count=$COUNT benchtime=$BENCHTIME baseline=$BASELINE soak=${SOAK_SECONDS}s"
echo "rough duration estimate: ~$(estimate) minutes (machine dependent)"

# ---------- 1. environment ----------
{
    echo "started_utc=$(date -u +%FT%TZ)"
    echo "source_sha=$(git rev-parse HEAD)"
    echo "branch=$(git branch --show-current)"
    "$GO_BIN" version
    "$GO_BIN" env GOOS GOARCH GOAMD64 GOGC GOMEMLIMIT CGO_ENABLED
    echo "nproc=$NPROC"
    echo "--- kernel"; uname -srvmo
    echo "--- cpu"; (command -v lscpu >/dev/null && lscpu) || grep -m1 'model name' /proc/cpuinfo
    echo "--- memory"; (command -v free >/dev/null && free -h) || true
    echo "--- cpu governor"; cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null || echo unknown
    echo "--- virtualization"; (command -v systemd-detect-virt >/dev/null && systemd-detect-virt) || echo unknown
    echo "--- cgroup"
    for f in /sys/fs/cgroup/cpu.max /sys/fs/cgroup/memory.max /sys/fs/cgroup/cpuset.cpus.effective; do
        [[ -r "$f" ]] && echo "$f=$(cat "$f")"
    done
    echo "--- load"; cat /proc/loadavg 2>/dev/null || uptime
    echo "--- ulimit"; ulimit -a
    echo "--- worktree"; git status --short --branch
} > "$RUN_DIR/environment.txt" 2>&1

# ---------- 2. correctness ----------
step "gofmt" gofmt.txt bash -c 'out="$(gofmt -l .)"; echo "$out"; test -z "$out"'
step "go vet" vet.txt "$GO_BIN" vet ./...
step "unit tests" unit.txt "$GO_BIN" test -count=1 ./...
step "race tests x$RACE_COUNT" race.txt "$GO_BIN" test -race -count="$RACE_COUNT" -timeout=60m ./...
step "phase Q python tooling" python.txt python3 -B -m unittest discover -s scripts/phaseq -p 'test_qa005_*.py'
OVERLAY_DIR="$(mktemp -d)/qa005-owned"
step "phase Q owned-buffer overlay (generate)" overlay-manifest.txt \
    python3 -B scripts/phaseq/qa005_owned_buffers_overlay.py --source "$ROOT_DIR" --output "$OVERLAY_DIR"
step "phase Q owned-buffer overlay (race x3)" overlay-race.txt \
    env GOMAXPROCS=2 "$GO_BIN" test -overlay "$OVERLAY_DIR/overlay.json" -race -count=3 -timeout=20m -run '^TestQA005OwnedOverlay' -v ./internal/core
rm -rf "$(dirname "$OVERLAY_DIR")"

# ---------- 3. benchmarks: current ----------
step "bench current (compare set)" bench-new.txt \
    "$GO_BIN" test -run '^$' -bench "$COMPARE_BENCH" -benchmem \
    -benchtime="$BENCHTIME" -count="$COUNT" -cpu="$CPUS" -timeout=600m ./internal/core
step "bench current (REV-only set)" bench-new-only.txt \
    "$GO_BIN" test -run '^$' -bench "$NEW_BENCH" -benchmem \
    -benchtime="$BENCHTIME" -count="$COUNT" -cpu="$CPUS" -timeout=180m ./internal/core

# ---------- 4. benchmarks: baseline ----------
if [[ "$BASELINE" != none ]]; then
    BASE_DIR="$(mktemp -d)/neta-baseline"
    if git rev-parse --verify --quiet "$BASELINE^{commit}" >/dev/null || git fetch --quiet origin "refs/tags/$BASELINE:refs/tags/$BASELINE"; then
        git worktree add --quiet --detach "$BASE_DIR" "$BASELINE"
        git -C "$BASE_DIR" rev-parse HEAD > "$RUN_DIR/baseline-sha.txt"
        # Baselines before DECISION_LOG §95 keep the implementation in the root package.
        BASE_PKG=.
        [[ -f "$BASE_DIR/internal/core/session.go" ]] && BASE_PKG=./internal/core
        step "bench baseline $BASELINE (compare set)" bench-old.txt \
            bash -c "cd '$BASE_DIR' && '$GO_BIN' test -run '^\$' -bench '$COMPARE_BENCH' -benchmem -benchtime='$BENCHTIME' -count='$COUNT' -cpu='$CPUS' -timeout=600m $BASE_PKG"
    else
        STEP_RESULTS+=("baseline ref $BASELINE not found: comparison skipped")
    fi
    cleanup
    BASE_DIR=""
fi

# ---------- 5. benchstat (optional; raw files are kept either way) ----------
if [[ -s "$RUN_DIR/bench-old.txt" && -s "$RUN_DIR/bench-new.txt" ]]; then
    step "benchstat baseline vs current" benchstat.txt \
        "$GO_BIN" run golang.org/x/perf/cmd/benchstat@latest -ignore pkg "$RUN_DIR/bench-old.txt" "$RUN_DIR/bench-new.txt"
fi

# ---------- 6. profiles at the highest CPU count ----------
for kind in Small Large; do
    bench=BenchmarkProfileBaseline; tag=small
    [[ "$kind" == Large ]] && { bench=BenchmarkProfileLargeBaseline; tag=large; }
    step "profiles $tag -cpu $MAX_CPU" "profile-$tag.txt" \
        "$GO_BIN" test ./internal/core -run '^$' -bench "^$bench\$" -benchmem -benchtime=10s -count=1 \
        -cpu="$MAX_CPU" -timeout=20m -outputdir="$RUN_DIR" \
        -cpuprofile="$RUN_DIR/cpu-$tag.pprof" -memprofile="$RUN_DIR/heap-$tag.pprof" \
        -mutexprofile="$RUN_DIR/mutex-$tag.pprof" -blockprofile="$RUN_DIR/block-$tag.pprof"
    for p in cpu heap mutex block; do
        if [[ -s "$RUN_DIR/$p-$tag.pprof" ]]; then
            "$GO_BIN" tool pprof -top -nodecount=40 "$RUN_DIR/$p-$tag.pprof" > "$RUN_DIR/$p-$tag-top.txt" 2>&1 || true
        fi
    done
done
rm -f "$RUN_DIR"/*.test
# A short execution trace (scheduler hand-offs); traces grow ~20 MB per second.
step "execution trace small -cpu $MAX_CPU (300ms)" trace-run.txt \
    "$GO_BIN" test ./internal/core -run '^$' -bench '^BenchmarkProfileBaseline$' -benchtime=300ms -count=1 \
    -cpu="$MAX_CPU" -timeout=10m -outputdir="$RUN_DIR" -trace="$RUN_DIR/trace-small.out"
rm -f "$RUN_DIR"/*.test

# ---------- 7. memory soak ----------
if [[ "$SOAK_SECONDS" != 0 ]]; then
    step "memory soak ${SOAK_SECONDS}s" soak.txt \
        env NETA_SOAK_SECONDS="$SOAK_SECONDS" "$GO_BIN" test -count=1 -v \
        -run '^TestMemoryStabilitySoak$' -timeout="$(( SOAK_SECONDS / 60 + 10 ))m" ./internal/core
fi
