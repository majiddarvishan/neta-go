# neta-go — Claude Code project instructions

`neta-go` is a Go library (module `github.com/majiddarvishan/neta-go`, root package `neta`) for
bounded, callback-oriented TCP messaging: Client / Server / Session with a Bind handshake,
Request/Response correlation, one-way messages, bounded queues and owner-scoped callback worker
pools. It is a wire-compatible Go port of the C++ **Pinex / neta-cpp 1.5.0** library.

Released comparison reference: **`v1.3.0`** at `4ac9974e6a55fb84804657ee181d6f4ab324aa2f`;
all release tags, including `v1.0.0`, remain immutable. Go 1.23+, no third-party dependencies.
Current work is the approved **Go-first redesign**, D-001..D-079 in `DESIGN-DECISIONS.fa.md`
and `design/IMPLEMENTATION-PLAN.fa.md`. Phase 1 (rows 101–104) is complete (§102).
Phase 2 rows 201–209 are complete with local acceptance evidence (§103–104), recorded
on 2026-12-28. Root `neta.go` is now generated from `internal/gofirst`; `internal/core`
remains unchanged for reference tests. Typed public constructors, connection ownership,
bounded callbacks and the message paths needed for Phase 2 are implemented.
Evidence: `.codex/archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE2_PUBLIC_2026-12-28.md`;
88 top-level / 283 leaf tests, race/shuffle ×20 and `make ci` passed on recorded
working inputs above HEAD `1735304`, not a final PR SHA. Phase 2 was committed/pushed
as `3d88fe9febbaba0e399e64d96c6ec8d75c21a177`. Phase 3 rows 301–307 are complete
under §105 with local acceptance on `9a804bfb493fdb14a74cac75885c3e5cdf362389`:
23 focused top-level / 97 leaf tests; three-package race/shuffle ×20 (2220 top-level /
7880 leaves), zero skips/fails; make ci, tooling tests, cluster race and real example
restart/reconnect smoke passed. All 189 recorded build inputs match that HEAD.
Evidence: `.codex/archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE3_2026-12-28.md`.
The completion docs were committed as `12c6d9c4bc6751ad54b11081b08f60fd8d03de6e`.
The continuation commit `665dcdc3f582fdcf1c8b2531f5da03f40492b22b` was pushed and verified.
Phase 4 rows 401–425 and Phase 5 rows 501–527 have local acceptance under
§106–107; Phase 6 row 601 has local mixed-version/behavioral evidence under §108.
Their reports are in `.codex/archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE{4,5,6}_2026-12-28.md`.
They were preserved with the Phase 6 readiness records in `93e8c1d0686696a28f1d89e68edf30d244d714bb`.
GF-602/603 remain OPEN for the complete D-078 matrix/durability; GF-604 has a
report and technical HOLD, with the owner's publication decision pending.
On 2026-12-28 §112 superseded the lab-only deferral: diagnose/fix generator lag,
run and record evaluation on the CURRENT host, and move two-host 10 Gb/s to
R5-10G-BACKLOG. Lack of the lab must not block local diagnostics. Full raw/sort
capacity is a separate observed blocker (about 1.119 TB raw / 691 GB scratch,
versus about 253 GB / 132 GB free); do not silently shorten the protocol and
call it complete. Hybrid timer/spin and byte-identical payload optimization are
tooling-only. Explicit single-host scope uses Linux CLOCK_MONOTONIC with matching
boot ID AND time namespace, never fake PTP/clock.csv or RTT/2. Tool code remains
isolated in `internal/r5`, `cmd/r5`, and `scripts/qualification`; see
`design/R5-TOOLS.fa.md`, the newest HANDOFF and
`.codex/archive/rev-2026-12/NETA_GO_R5_LOCAL_2026-12-28.md` for local evidence.
The follow-up §113 TCP diagnosis is recorded in
`.codex/archive/rev-2026-12/NETA_GO_R5_TCP_DIAGNOSIS_2026-12-28.md`: repeated pending
scans/global notification and lock contention are measured hotspots; response
credits and incoming queue caps explain distinct refusal classes. No runtime fix
has been applied or authorized by the diagnosis request.
Short local probes do not establish dedicated two-host qualification, accepted
one-way SLA, the complete 75-run matrix or the 720m-request run.
The earlier save/push authorizations are not standing authorization for future commits/pushes. No release, performance
qualification or whole-runtime readiness claim.
Older Phase Q qualification remains separate.

The owner writes in Persian; `.codex/` docs mix Persian prose with English technical terms.
Reply in the language the owner uses.

## Where to look

| Need | File |
|---|---|
| Code map, runtime model, defaults | [.claude/context/architecture.md](context/architecture.md) |
| Current status, open work packages | [.claude/context/project-status.md](context/project-status.md) |
| Structure cleanup task list (STRUCT-*) | [.claude/context/structure-cleanup.md](context/structure-cleanup.md) |
| Governance rules (approvals, tags, evidence, PRs) | [.claude/context/workflow-rules.md](context/workflow-rules.md) |
| Guide to the `.codex/` engineering record | [.claude/context/codex-index.md](context/codex-index.md) |
| Knowledge-graph memory (MCP Memory Server) | [.claude/memory/README.md](memory/README.md) |
| Canonical task tracker (source of truth) | `.codex/TASKS.md` |
| Architecture / owner decisions (source of truth) | `.codex/DECISION_LOG.md`; Go-first D-001..D-079 in `DESIGN-DECISIONS.fa.md` (authorized by §102) |
| Running handoff log (newest entries on top) | `.codex/HANDOFF.md` |
| Public user docs | `README.md`, `docs/*.md`, `examples/README.md` |

`.codex/` is authoritative. Files under `.claude/` are a summary for fast orientation;
if they disagree with `.codex/`, trust `.codex/` and update `.claude/`.

## Commands

```bash
make check        # gofmt + go vet + uncached unit tests (scripts/ci/ci-check.sh check)
make race         # uncached race detector
make ci           # pre-merge gate: verify + smoke + wire-compat (replaces GitHub CI)
make verify       # all correctness checks
make wire-compat  # pinned Pinex C++ 1.5.0 golden fixtures + Go codec tests (needs g++)
make smoke        # coverage + paired Client/Server example smoke
make perf-smoke   # short benchmark smoke (advisory only)
go test -count=1 ./...                      # quick full test run (~1 min)
go test -race -count=1 -run '^TestName$' ./internal/core  # single test under race
go generate ./...                           # regenerate neta.go after changing exported names in internal/core
python3 -B -m unittest discover -s scripts/phaseq -p "test_qa005_*.py"  # Phase Q Python evidence tooling tests
```

Artifacts go to `artifacts/` (git-ignored). Heavy targets (`make benchmark`, `make soak`,
`scripts/phaseq/qa005_noise_probe.sh`) are **not** to be run without explicit owner authorization.

## Hard rules (summary — details in workflow-rules.md)

1. `main` is protected: work on a branch and merge through a PR. There is no GitHub CI
   (DECISION_LOG §94): run `make ci` locally on the PR head and record its result before merging.
2. Never create, move or delete tags (`v1.0.0`, `v1.0.0-rc.1` are immutable).
3. Do not change public API, wire format, defaults or production Go code without an explicit
   owner decision recorded in `.codex/DECISION_LOG.md`.
4. Never claim PASS/qualification without evidence (exact SHA, command and its output).
   Partial evidence stays `OPEN` / `INCONCLUSIVE`; the Performance Gate stays DISABLED and no
   numeric SLA/baseline is approved.
5. Every status change is recorded in `.codex/TASKS.md` (checkbox + evidence) and
   `.codex/HANDOFF.md` (new entry at the top); decisions go in `.codex/DECISION_LOG.md`.
6. Before deleting a branch, confirm all its unique source/docs are already on `main`.
