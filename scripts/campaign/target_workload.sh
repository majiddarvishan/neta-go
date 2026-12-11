#!/usr/bin/env bash
# Open-loop target-workload latency run (advisory evidence only, no SLA).
#
# Owner target (2026-12-11): ~1 KiB messages, 100k messages/s, up to 100
# Sessions, latency budget 2 ms. Runs TestTargetWorkload for neta (copying
# SendRequest), neta-owned (SendRequestOwned) and a raw-TCP reference, then
# repeats the single-Session case with the per-Session outstanding Request
# limit raised to 512 (default 128; in-flight ≈ rate × latency).
#
# Usage (repository root, on the dedicated server):
#   bash scripts/campaign/target_workload.sh
#
# Tunables: NETA_TARGET_RATE, NETA_TARGET_PAYLOAD, NETA_TARGET_SECONDS,
# NETA_TARGET_SESSIONS, NETA_TARGET_BUDGET_US (see target_workload_test.go).
# Output: artifacts/target-workload/target-<UTC>-<sha>.md
set -uo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT_DIR"
GO_BIN="${GO:-go}"
SHA="$(git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)"
OUT_DIR="artifacts/target-workload"
mkdir -p "$OUT_DIR"
REPORT="$OUT_DIR/target-$(date -u +%Y%m%dT%H%M%SZ)-$SHA.md"

export NETA_TARGET=1
export NETA_TARGET_RATE="${NETA_TARGET_RATE:-100000}"
export NETA_TARGET_PAYLOAD="${NETA_TARGET_PAYLOAD:-1024}"
export NETA_TARGET_SECONDS="${NETA_TARGET_SECONDS:-10}"
export NETA_TARGET_BUDGET_US="${NETA_TARGET_BUDGET_US:-2000}"
export NETA_TARGET_OUT="$ROOT_DIR/$REPORT"

{
  echo "# neta-go target workload — ADVISORY EVIDENCE ONLY (no SLA/baseline)"
  echo
  echo "- source: \`$SHA\` ($(git rev-parse --abbrev-ref HEAD 2>/dev/null))"
  echo "- $("$GO_BIN" version)"
  echo "- kernel: $(uname -sr), nproc=$(nproc)"
  echo "- cpu: $(lscpu 2>/dev/null | sed -n 's/^Model name: *//p')"
  echo "- governor: $(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null || echo unknown)"
  echo "- load: $(cut -d' ' -f1-3 /proc/loadavg 2>/dev/null)"
  echo
  echo "## Default library configuration"
  echo
} > "$REPORT"

run() {
  local label="$1"
  shift
  echo "== $label"
  env "$@" "$GO_BIN" test -run '^TestTargetWorkload$' -count=1 -timeout 60m ./internal/core >/dev/null
  local rc=$?
  echo "   rc=$rc"
  if [[ $rc -ne 0 ]]; then
    echo "- **$label failed: rc=$rc**" >> "$REPORT"
  fi
}

run "default config, sessions ${NETA_TARGET_SESSIONS:-1,10,100}" \
  NETA_TARGET_SESSIONS="${NETA_TARGET_SESSIONS:-1,10,100}"

printf '\n## Single Session with max outstanding Requests = 512\n\n' >> "$REPORT"
run "single Session, max outstanding 512" \
  NETA_TARGET_SESSIONS=1 NETA_TARGET_IMPL=neta,neta-owned NETA_TARGET_MAX_OUTSTANDING=512

echo "report: $REPORT"
