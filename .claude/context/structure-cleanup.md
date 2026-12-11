# Repository structure cleanup — task list

Owner decision 2026-12-11 (DECISION_LOG §93): do Level 1, then Level 2, each in its own PR.
Level 3 is optional and not authorized yet. No production Go code, public API, wire format
or defaults change in any level. Canonical status stays in `.codex/TASKS.md` (STRUCT-*).

Status legend: `[x]` done · `[ ]` open · `[-]` not authorized

## Level 1 — cleanup (PR: `chore/structure-cleanup-l1`)

- [x] **STRUCT-L1-01** Untrack the 26 `scripts/__pycache__/*.pyc` files; add `__pycache__/`
      and `*.pyc` to `.gitignore`; drop the now-pointless `git checkout -- scripts/__pycache__`
      line from `scripts/rev_server_campaign.sh`.
- [x] **STRUCT-L1-02** Delete five one-shot workflows whose triggers can no longer fire:
      `publish-integration-rc-tag.yml`, `publish-v1-ga.yml`, `cleanup-merged-release-branches.yml`
      (triggered by dated `.codex/*APPROVAL*` / `*VERIFIED*` files), `qa-final-validation.yml`,
      `examples-dev-light.yml` (triggered by deleted branches). They stay readable at tag `v1.0.0`;
      `docs/RELEASE_READINESS.md` links now point there.
- [x] **STRUCT-L1-03** Remove the local, untracked `neta-go.test` binary (12 MB; already ignored).
- [ ] **STRUCT-L1-04** PR checks green (`Go`, C++ wire) and squash merge.

## Level 2 — folders (PR: `chore/structure-cleanup-l2`, after L1 is merged)

- [ ] **STRUCT-L2-01** Split `scripts/` (44 flat files):
      - `scripts/ci/` — `ci-check.sh`, `example-smoke.sh`, `examples-dev-smoke.sh`,
        `local-final-validation.sh`, `performance.sh`
      - `scripts/phaseq/` — `phase-q-*.sh`, `qa005_*.sh`, `qa005_*.py`
      - `scripts/phaseq/tests/` — `test_qa005_*.py`
      - `scripts/campaign/` — `rev_server_campaign.sh`, `target_workload.sh`
      Update every caller: `Makefile`, `.github/workflows/*.yml`, scripts that call each other,
      Python imports in tests, docs and `.claude/CLAUDE.md` commands.
- [ ] **STRUCT-L2-02** Move dated `.codex/` reports (≈73 of 77 files) into `.codex/archive/`
      (`design-2026-11/`, `release-v1.0/`, `phase-q/`, `rev-2026-12/`). Keep `TASKS.md`,
      `DECISION_LOG.md`, `HANDOFF.md`, `README.md` at the top. Rewrite relative links with a
      script and check that no link is broken.
- [ ] **STRUCT-L2-03** Move release notes to `docs/releases/` (`RELEASE_V1.0.0_NOTES.md`,
      `RELEASE_V1.1.0_NOTES.md`); fix links in `README.md`, `CHANGELOG.md`, `STATUS.md`.
- [ ] **STRUCT-L2-04** Verify: `make verify`, `python3 -B -m unittest` on the moved tests,
      V20 overlay generation, link check; PR checks green; squash merge.

## Level 3 — root Go file names (optional)

- [-] **STRUCT-L3-01** Rename phase-named tests (`phase_q_cor02_test.go`, `qa004_*`, `qa005_*`)
      to behaviour names and give benchmarks/harnesses a shared `bench_*` prefix. Touches
      Phase Q tooling and workflows. Waiting for an owner decision.

## Not recommended

- Splitting the implementation into `internal/...` packages: tightly coupled to Session
  internals; high cost (new V21 overlay, tests, behaviour risk) for little gain.
