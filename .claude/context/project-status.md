# Project status (snapshot 2026-12-10; source: `.codex/TASKS.md`, `.codex/HANDOFF.md`)

Always re-read the top of `.codex/HANDOFF.md` and `.codex/TASKS.md` before acting: they are newer
than this file whenever they disagree.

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

### Improvement backlog (2026-12-10, PROPOSED, not authorized)
Senior review for the owner goal "ease of use + high performance":
`.codex/NETA_GO_ARCHITECTURE_PERFORMANCE_USABILITY_REVIEW_2026-12-10.md`; 24 tasks REV-P01…P07,
REV-U01…U09, REV-S01…S03, REV-Q01…Q04, REV-D01 in `.codex/TASKS.md` (separate from the 17 Phase Q
packages). Top items: writev batching (P01), buffered reader (P02), O(1) FIFO request deadlines (P03,
supersedes QA-004 linear-scan decision), sync `Request(ctx)` (U01), Client send methods (U02),
`Server.Session(id)` (U03), pluggable Dialer/Listener for TLS (U06).

## Pending housekeeping noted in HANDOFF
- Branch cleanup after preserving unique docs (Q-COR-03 seed-replay note is now on main).
- Pinex temporary branch `test/neta-go-qcor04-live-harness-2026-11-22` (in the C++ repo) — keep until
  evidence no longer needed.
- Locally only `main` exists (remote `origin` = `git@github.com:majiddarvishan/neta-go.git`).
