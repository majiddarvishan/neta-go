GO ?= go

.PHONY: help ci check verify race wire-compat benchmark smoke perf-smoke soak qa005-report

help:
	@echo "Available targets:"
	@echo "  make ci          - pre-merge gate: verify + smoke + wire-compat (replaces GitHub CI)"
	@echo "  make check       - gofmt, go vet and uncached unit tests"
	@echo "  make race        - uncached race detector"
	@echo "  make verify      - all correctness checks"
	@echo "  make wire-compat - pinned Pinex C++ 1.5.0 golden fixtures + Go codec tests (needs g++)"
	@echo "  make perf-smoke  - short benchmark smoke test"
	@echo "  make benchmark   - complete benchmark, soak and profiles"
	@echo "  make smoke       - coverage snapshot and paired Client/Server example smoke"
	@echo "  make soak        - mixed-payload memory soak (300..1800s)"
	@echo "  make qa005-report - report-only Core QA-005 qualification snapshot"

ci: verify smoke wire-compat
	@echo "Pre-merge gate (make ci): PASS"

check:
	@GO="$(GO)" bash scripts/ci/ci-check.sh check

race:
	@GO="$(GO)" bash scripts/ci/ci-check.sh race

verify:
	@GO="$(GO)" bash scripts/ci/ci-check.sh verify

wire-compat:
	@GO="$(GO)" bash scripts/ci/wire-compat.sh

perf-smoke:
	@GO="$(GO)" bash scripts/ci/performance.sh smoke

benchmark:
	@GO="$(GO)" bash scripts/ci/performance.sh full

smoke:
	@GO="$(GO)" ARTIFACT_DIR="$${ARTIFACT_DIR:-artifacts/smoke}" bash scripts/ci/example-smoke.sh

soak:
	@GO="$(GO)" bash scripts/ci/performance.sh soak

qa005-report:
	@bash scripts/phaseq/qa005_report.sh
