# Project status (updated 2026-12-29; source: `.codex/TASKS.md`, `.codex/HANDOFF.md`)

Always re-read the top of `.codex/HANDOFF.md` and `.codex/TASKS.md` before acting: they are newer
than this file whenever they disagree.

## Go-first redesign — current work

- The 72 Phase 1–5 rows and GF-601 have historical local evidence. `GF-IMPL-AUDIT`
  mapped D-001..D-079 on `fe0f773`. Under §127 all four reproduced defects were fixed:
  queued sends after expiry/cancellation (GF-FIX-016), late reply admission during Stop
  (029), reconnect after intentional Unbind (022), and unused response credits (034).
  The original audit probes, new regressions and `make ci` passed locally on working
  inputs above that HEAD, not on a final PR SHA. See `.codex/TASKS.md` and
  `.codex/archive/rev-2026-12/NETA_GO_GF_FIXES_2026-12-29.md`. §128 closed both evidence gaps:
  D-020 default/custom accounting boundaries and live buffer retention, and D-036
  application-side stale result suppression over TCP. Focused race/shuffle ×20 and
  `make ci` passed locally without further production changes. See
  `.codex/archive/rev-2026-12/NETA_GO_GF_EVIDENCE_2026-12-29.md`.
  The IO and writer fixes (§120/122) and separate local
  capture/pacing/health assessments (§125) are recorded through `fe0f773`.
  Reply diagnosis, generator validity and full evaluation remain open; GF-604 is on HOLD.

### Earlier evidence through §114 (2026-12-28)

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
  Phase 4 rows 401–425 and Phase 5 rows 501–527 have local acceptance under
  §106–107; Phase 6 row 601 has local mixed-version/behavioral evidence under §108.
  Completion/readiness records were saved in `93e8c1d0686696a28f1d89e68edf30d244d714bb`.
  Reports: `.codex/archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE{4,5,6}_2026-12-28.md`.
  GF-602/603 remain OPEN for the complete D-078 matrix/durability; GF-604 has
  technical HOLD and awaits R5 evidence plus the owner's publication decision.
  Owner §112 now directs evaluation on THIS host and puts two-host 10 Gb/s into
  R5-10G-BACKLOG, superseding §110's lab-only deferral. Local diagnosis/execution
  must proceed without waiting for lab addresses. Full raw/sort storage does not
  fit (about 1.119 TB raw + 691 GB scratch versus 253 GB / 132 GB free); explicitly
  reduced-duration probes are not the complete 75-run or 720m-request campaign.
  Hybrid timer/spin plus byte-identical payload optimization reduce measured
  generator lag. Single-host mode uses common Linux CLOCK_MONOTONIC; matching
  boot ID AND time namespace are required, not fake PTP or RTT/2. `internal/r5`,
  `cmd/r5`, and the Python tools remain isolated; that tooling-only step did not
  change runtime/API/wire. The later runtime correction has separate §114 authority.
  Guide: `design/R5-TOOLS.fa.md`; latest report:
  `.codex/archive/rev-2026-12/NETA_GO_R5_LOCAL_2026-12-28.md`.
  Three real-file dry probes (120k/s, 5s) had exact injection P99
  39476/60875/40637 ns, no drops. Fifteen TCP probes were recorded with verified
  raw bytes: 5/6 reference timing gates passed, 0/9 candidate gates passed, and
  8/9 candidate cases had recorded reject/Busy. Do not equate dry improvement
  with TCP acceptance. make ci, focused race/shuffle x20 and 66 Python tests
  passed on stable inputs; the opt-in pacing diagnostic intentionally skips in
  ordinary correctness runs. Follow-up §113 diagnosis (no applied fix) measured
  repeated pending scans and shared-owner notification/lock contention; P/M hit
  64-MiB response credits at about 64 full default reservations per session, while
  T/100 filled per-session inbound frame queues and returned Busy. Discard also
  caused material allocation churn. Clock-only diagnostic changes did not cure
  the failure. Full report and confidence limits:
  `.codex/archive/rev-2026-12/NETA_GO_R5_TCP_DIAGNOSIS_2026-12-28.md`.
  The later owner request "شروع اصلاح" supplied that separate decision in §114.
  The narrow runtime timer/readiness fix is implemented: indexed deadline heap,
  session/worker coalesced readiness with relay, lazy observers and definitive stop
  distinct from graceful cancellation. Runtime/API regression, race/shuffle x20,
  make ci, tooling/process smokes and cluster race passed on 254 stable inputs.
  Fresh post-fix evidence is recorded: 15 fully reconciled short TCP probes plus
  four sequential profile/CLI controls. T/100 improved from 92398 OK/407602 Busy
  to 500000 OK/no Busy, exact injection P99 72019 ns. The source timer stack fell
  from 14.99s/42.20% to 0.01s/0.056% of sampled CPU; scheduling is not free.
  Only 3/9 candidate measurement timing gates passed; T/1 still had 70 timeouts,
  64 Busy and 108432 direct rejects. Warmup failures and worse results are retained.
  No performance acceptance or complete D-078 claim follows. Final ledger SHA:
  `d074b2ce79f0aca7ba8ff553f31d9d378536af087c49414bf021d12567b72504`.
  Requested summary updates to `.claude/CLAUDE.md` and `workflow-rules.md` were
  denied by tool permissions and were not retried; `.codex` remains authoritative.
  Report at §114: `.codex/archive/rev-2026-12/NETA_GO_R5_TCP_FIX_2026-12-28.md`.
  No automatic commit/push, PR, release or tag change is authorized.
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
