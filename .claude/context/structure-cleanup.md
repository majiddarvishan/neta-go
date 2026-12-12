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
- [x] **STRUCT-L2-04** Verified and merged: PR #64 (all checks incl. Phase Q PASS), squash `d124183`.

## Level 3 — root Go file names (optional)

- [-] **STRUCT-L3-01** (superseded by L3-02) Rename phase-named tests (`phase_q_cor02_test.go`, `qa004_*`, `qa005_*`)
      to behaviour names and give benchmarks/harnesses a shared `bench_*` prefix. Touches
      Phase Q tooling and workflows. Waiting for an owner decision.

## GitHub CI removal (DECISION_LOG §94, PR: `chore/remove-ci`)

- [x] **CI-REMOVE-01** Delete all 10 workflows; add `make wire-compat` (pinned C++ golden check,
      needs `g++`) and `make ci` (verify + smoke + wire-compat) as the local pre-merge gate.
- [x] **CI-REMOVE-02** Required checks removed from `main` protection. A PR is now required
      explicitly (0 approvals, so the owner merges own PRs); force-push and deletion stay blocked.

## Level 3b — implementation into `internal/core` (owner chose this, DECISION_LOG §95)

- [x] **STRUCT-L3-02** All implementation and package-internal tests moved to `internal/core`;
      root `neta.go` is a generated alias facade with the package docs (`go generate ./...`,
      guarded by `TestFacadeUpToDate` in `internal/facadegen`). Root: 74 → 11 files; the only
      Go files are `neta.go` and `example_quickstart_test.go`. Public API identical (176 entries checked);
      test list identical (201). Cost: `go doc` no longer lists methods of aliased types.
- [x] **STRUCT-L3-03** PR #66 merged (squash `70301a4`, tree identical to the tested `1ab4939`).

## Server API without Session (DECISION_LOG §96, §97, branch `feature/v2-server-api`)

- [x] **V2-API-01** Server handlers get the SystemID; `server.SendRequest/SendNoWait/Request(systemID, ...)`;
      `server.SendResponse(req, ...)`; `Connection(s)`, `CloseConnection`, `UnbindConnection`.
- [x] **V2-API-03** No `/v2` module path and no migration layer: the library has no users yet (§97).
- [x] **V2-API-02** PR #68 merged (squash `df96954`). The next release tag needs a separate decision (must be `v1.x`, §97).

## Cluster examples (DECISION_LOG §98, branch `feature/cluster-examples`)

- [x] **EX-CLUSTER-01** `examples/cluster`: `server` (answers many Clients, sends to one Client by SystemID)
      and `clients` (fleet over several servers, choose senders); goconfig + logger; high-load design; e2e test.
- [x] **EX-CLUSTER-02** PR #70 merged (squash `383ebfa`).
- [x] **REL-120** Release `v1.2.0` (§99): PR #71 merged (`14c9545`), tag `v1.2.0` pushed.

