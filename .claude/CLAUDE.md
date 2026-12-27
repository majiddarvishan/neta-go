# neta-go — Claude Code project instructions

`neta-go` is a Go library (module `github.com/majiddarvishan/neta-go`, root package `neta`) for
bounded, callback-oriented TCP messaging: Client / Server / Session with a Bind handshake,
Request/Response correlation, one-way messages, bounded queues and owner-scoped callback worker
pools. It is a wire-compatible Go port of the C++ **Pinex / neta-cpp 1.5.0** library.

Released comparison reference: **`v1.3.0`** at `4ac9974e6a55fb84804657ee181d6f4ab324aa2f`;
all release tags, including `v1.0.0`, remain immutable. Go 1.23+, no third-party dependencies.
Current work is the approved **Go-first redesign**, D-001..D-079 in `DESIGN-DECISIONS.fa.md`
and `design/IMPLEMENTATION-PLAN.fa.md`. Phase 1 (rows 101–104) is complete (§102).
The owner started Phase 2 on 2026-12-27 (§103). New connection-only foundations are
staged in `internal/gofirst`; root `neta.go` still exposes the reference `internal/core`.
Shared settings validation, bounded OnClose/OnBound delivery, internal role-specific
connection constructors, Listener ownership and a control-only reader are implemented.
Stream/message admission and the public API are not migrated.
Rows 201–204, 206 and 208 are PARTIAL; 205, 207 and 209 OPEN. No full Phase 2 or
new-public-API claim.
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
