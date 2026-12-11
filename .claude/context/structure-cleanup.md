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
- [x] **STRUCT-L1-04** PR #63 checks green (`Go`, C++ wire) and squash merged as `b15829b`.

## Level 2 — folders (PR: `chore/structure-cleanup-l2`, after L1 is merged)

- [x] **STRUCT-L2-01** Split `scripts/` (44 flat files):
      - `scripts/ci/` — `ci-check.sh`, `example-smoke.sh`, `examples-dev-smoke.sh`,
        `local-final-validation.sh`, `performance.sh`
      - `scripts/phaseq/` — `phase-q-*.sh`, `qa005_*.sh`, `qa005_*.py` and their `test_qa005_*.py`
        (tests stay next to their modules: a separate `tests/` folder would have meant
        rewriting the imports of 13 test files for no gain)
      - `scripts/campaign/` — `rev_server_campaign.sh`, `target_workload.sh`
      Makefile, workflows, docs and `.claude` commands updated. Scripts that run code from
      another checkout (`qa005_qualify.sh`, `qa005_baseline_capture.sh`) accept both the old
      flat and the new layout; `phase-q-cor01.sh` still runs v1.0.0's own scripts inside the
      v1.0.0 worktree.
- [x] **STRUCT-L2-02** Moved 73 dated `.codex/` reports into `.codex/archive/`
      (`design-2026-11/` 32, `release-v1.0/` 10, `phase-q/` 30, `rev-2026-12/` 1). `TASKS.md`,
      `DECISION_LOG.md`, `HANDOFF.md`, `README.md` stay at the top. Links and path mentions were
      rewritten by script; repo-wide relative-link check: 0 broken (also fixed 3 links that
      Level 1 had broken, now pointing to tag `v1.0.0`).
- [x] **STRUCT-L2-03** Moved release notes to `docs/releases/` (`RELEASE_V1.0.0_NOTES.md`,
      `RELEASE_V1.1.0_NOTES.md`); links fixed.
- [ ] **STRUCT-L2-04** Verify and merge. Local: `make check` PASS, `make smoke` PASS, Phase Q
      Python tests OK, V20 overlay generated + 27 overlay tests PASS, ORD-EVID workflow
      assertions PASS, 0 broken links. Remaining: PR checks green and squash merge.

## Level 3 — root Go file names (optional)

- [-] **STRUCT-L3-01** Rename phase-named tests (`phase_q_cor02_test.go`, `qa004_*`, `qa005_*`)
      to behaviour names and give benchmarks/harnesses a shared `bench_*` prefix. Touches
      Phase Q tooling and workflows. Waiting for an owner decision.

## GitHub CI removal (DECISION_LOG §94, PR: `chore/remove-ci`)

- [x] **CI-REMOVE-01** Delete all 10 workflows; add `make wire-compat` (pinned C++ golden check,
      needs `g++`) and `make ci` (verify + smoke + wire-compat) as the local pre-merge gate.
- [ ] **CI-REMOVE-02** Remove the required checks `test` and `Verify Go wire codec…` from `main`
      branch protection (PR requirement stays).

## Not recommended

- Splitting the implementation into `internal/...` packages: tightly coupled to Session
  internals; high cost (new V21 overlay, tests, behaviour risk) for little gain.
