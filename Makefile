GO ?= go

.PHONY: help check verify race benchmark smoke perf-smoke soak qa005-report

help:
	@echo "Available targets:"
	@echo "  make check       - gofmt, go vet and uncached unit tests"
	@echo "  make race        - uncached race detector"
	@echo "  make verify      - all correctness checks"
	@echo "  make perf-smoke  - short benchmark smoke test"
	@echo "  make benchmark   - complete benchmark, soak and profiles"
	@echo "  make smoke       - coverage snapshot and paired Client/Server example smoke"
	@echo "  make soak        - mixed-payload memory soak (300..1800s)"
	@echo "  make qa005-report - report-only Core QA-005 qualification snapshot"

check:
	@GO="$(GO)" bash scripts/ci/ci-check.sh check

race:
	@GO="$(GO)" bash scripts/ci/ci-check.sh race

verify:
	@GO="$(GO)" bash scripts/ci/ci-check.sh verify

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
