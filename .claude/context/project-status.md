# Project status (updated 2026-12-28; source: `.codex/TASKS.md`, `.codex/HANDOFF.md`)

Always re-read the top of `.codex/HANDOFF.md` and `.codex/TASKS.md` before acting: they are newer
than this file whenever they disagree.

## Go-first redesign — current work

- The owner approved D-001..D-079 in `DESIGN-DECISIONS.fa.md` and started Phase 1 on
  2026-12-27 (`.codex/DECISION_LOG.md` §102). The earlier D-079 deferral has ended.
- `design/IMPLEMENTATION-PLAN.fa.md` is the approved six-phase plan. Rows 101–104
  are complete with local correctness evidence in
  `.codex/archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE1_2026-12-27.md` and
  `artifacts/go-first-phase1-20261227-final/`. Both snapshots passed `make ci`;
  independent codec/TCP tests passed normal and race ×10 without skips. C++ live is
  NOT_CHECKED. Phase 2 has started (§103): independent connection foundations in
  `internal/gofirst` passed 28 top-level tests, race/shuffle ×20 and `make ci`.
  Evidence: `.codex/archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE2_FOUNDATION_2026-12-27.md`.
  Continuation after pushed commit `8849008`: shared Session/Owner/Worker/Reconnect
  settings validation and real bounded OnClose delivery passed 43 top-level tests,
  race/shuffle ×20 and `make ci` (90.1% coverage in the new package).
  Continuation after pushed `43eec8d`: internal role-specific connection constructors,
  Listener ownership, bounded OnBound/Application and a control-only TCP reader passed
  65 top-level tests / 138 leaves, race/shuffle ×20 without skips and `make ci`;
  coverage 92.7%. Final Phase 2 continuation (§104) migrated the root facade,
  typed configs, examples and required message/lifecycle paths to `internal/gofirst`.
  Rows 201–209 are complete: 88 top-level / 283 leaf tests, race/shuffle ×20 without
  skips, `make ci`, cluster e2e race and real restart/reconnect smoke passed.
  Evidence: `.codex/archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE2_PUBLIC_2026-12-28.md`;
  working inputs above HEAD `1735304`, not a committed final PR SHA.
  Phase 2 was committed/pushed as `3d88fe9febbaba0e399e64d96c6ec8d75c21a177`.
  Phase 3 rows 301–307 are complete under §105 on `9a804bfb493fdb14a74cac75885c3e5cdf362389`:
  23 focused top-level / 97 leaves; three-package race/shuffle ×20 (2220 top-level /
  7880 leaves), zero skips/fails; make ci, five tooling tests, cluster race and real
  restart/reconnect smoke passed. All 189 recorded build inputs match that HEAD.
  Manifest: `artifacts/go-first-phase3-20261228-verified/manifest.json`;
  report: `.codex/archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE3_2026-12-28.md`.
  Completion docs were committed as `12c6d9c4bc6751ad54b11081b08f60fd8d03de6e`.
  Continuation commit `665dcdc3f582fdcf1c8b2531f5da03f40492b22b` was pushed and verified.
  Phase 4 rows 401–425 started under §106 on 2026-12-28 at that clean HEAD.
  Controlled tests and safe-boundary internal panic containment/reporting are in progress.
  PASS_LOCAL_PHASE4_CHECKS: 38 focused top-level / 480 leaves; race/shuffle ×20
  (2980 top-level / 17480 test leaves plus one Example), make ci, tooling/cluster
  and real restart/reconnect smoke. Input fingerprint (198 files):
  `690d0ef962c746563d0a58b6bfc09d7da23120ab86c8b969f8404330a3bac70a`.
  Report: `.codex/archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE4_2026-12-28.md`.
  Next: finish internal recovery boundaries and producer/report saturation with
  Stop independence; then capture final Phase 4 acceptance. All 56 Phase 4–6
  rows remain open; no background tasks remain. On 2026-12-28 the owner authorized
  committing/pushing this WIP and continuation records to the current branch. Consult
  Git and the newest HANDOFF entry for the result; future automatic commits/pushes
  are not authorized.
- Comparison reference: v1.3.0 at `4ac9974e6a55fb84804657ee181d6f4ab324aa2f`.
  Phase 1 does not change production Go, API, wire or defaults.
- Phase Q qualification remains separate; no performance acceptance, heavy R5 run,
  C++ changes, release or tag changes follow from this authorization.

The sections below preserve the **historical 2026-12-10 snapshot**, not current branch or release state.

## History in one paragraph

2026-11-16: review of a sample Go server and the C++ Pinex 1.5.0 wire protocol; name `neta-go`
approved (NAM-001). 11-16..17: API/config/performance/resource/worker designs, owner decisions
(WORKER-001..009, API-001..004, PERF-002..004), Architecture Freeze. 11-17: Phases 1–8 implemented
and CI-verified (wire, session transport, resource admission, worker scheduler, client/server,
live interop + fault injection, performance baseline). 11-18: Session protocol versioning
(V1/V2, V2 default, NUL-free V2 Bind, 20-byte SystemID); QA-004/005/007 work.
11-19: Phase D development (16/16) → 14 runnable examples, `WithClientOnRequestHandler`.
11-20: `v1.0.0-rc.1` tag, then official **`v1.0.0`** GA under owner override (qualification
incomplete, disclosed). 11-20..22: Phase Q software-only steps 1–10 (PRs #41–#59), docs PR #60.

## Current state

- `main` HEAD `d81608f` (PR #60, docs). Last runtime-code-relevant merge: PR #59 (`0ffd89f`),
  test/harness only; production Go/API/wire unchanged since `v1.0.0`.
- Local check 2026-12-10: `go build`, `go vet`, `go test -count=1 ./...` all PASS (Go 1.27.1, WSL2).
- **17 open normalized work packages = 8 Qualification + 7 Owner Decisions + 2 Release.**

### Qualification (open)
- **Q-ENV-01** reference host + A/A noise (needs dedicated machine). Sub-item QENV-AA-02.ORD-EVID
  tooling in progress; all results `DRIFT-INCONCLUSIVE`.
- **Q-COR-02** full stress/load/reconnect + teardown (bounded harness merged).
- **Q-COR-03** extended fuzz/mutation (seed replay + 1s/target smoke 7/7 PASS).
- **QA-004** pending-deadline-scan P99 vs approved SLA. **QA-005** 8 Core/24 Full, 10 pairs, 95%.
- **MEM-004** attributable retained memory (V19 fail-closed guard; INCONCLUSIVE).
- **MEM-005** observer overhead/sampling bias. **MEM-006** 30-min soak on reference host.
- Closed: Q-COR-01 (exact v1.0.0 correctness), Q-COR-04 (live C++ interop scope), QA-007.

### Owner decisions (open)
OD-BASE-01 numeric baseline, OD-SLA-01 absolute SLAs, OD-GATE-01 Performance Gate (DISABLED),
OD-NOTES-01 release-notes approval, OD-CHECK-01 rename C++ required-check context,
PV-02 version negotiation (future), PV-04/05 capability/version extensions (future).

### Release (open)
R-01 exact-SHA release evidence/gate review; R-02 protected-main policy & publisher preflight.
P9-06 (publication) closed under owner override §85.

### Improvement backlog (2026-12-10) — implemented on branch, PR not opened
Owner authorized all 24 REV items (DECISION_LOG §87). Branch `feature/rev-improvements-2026-12-10`
(one commit per item, pushed). 19 DONE, 4 PARTIAL (P05 pool sharding deferred; S02 default
unchanged; Q04 Phase Q file names kept; D01 no archiving), P06 evaluated/not adopted (owner decision).
Additive API only, no wire/default change. Merge with **squash** (a test binary is in branch history).
Review: `.codex/archive/rev-2026-12/NETA_GO_ARCHITECTURE_PERFORMANCE_USABILITY_REVIEW_2026-12-10.md`; status: `STATUS.md`.

## Pending housekeeping noted in HANDOFF
- Branch cleanup after preserving unique docs (Q-COR-03 seed-replay note is now on main).
- Pinex temporary branch `test/neta-go-qcor04-live-harness-2026-11-22` (in the C++ repo) — keep until
  evidence no longer needed.
- Locally only `main` exists (remote `origin` = `git@github.com:majiddarvishan/neta-go.git`).
