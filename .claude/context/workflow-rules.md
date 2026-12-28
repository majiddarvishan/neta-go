# Workflow and governance rules

Derived from `.codex/DECISION_LOG.md`, `.codex/TASKS.md` and `.codex/HANDOFF.md`. The project is
run as an owner-gated, evidence-driven process; these rules are as important as the code.

## Authority
- The **owner** (repo owner) approves designs, defaults, API/wire changes, releases, tags,
  baselines, SLAs and gates. Options are presented as "Option A/B/…"; a decision is binding only
  when recorded in `DECISION_LOG.md` (numbered §) and reflected in `TASKS.md`.
- Never infer approval from an earlier, narrower approval. Each new scope needs its own.
- Present choices with a recommendation; do not implement an unapproved option.

## Code changes
- Go-first work: D-001..D-079 in `DESIGN-DECISIONS.fa.md` and the six-phase
  `design/IMPLEMENTATION-PLAN.fa.md` are approved under `.codex/DECISION_LOG.md` §102
  (2026-12-27). Phase 1 records the v1.3.0 reference and protocol/reuse evidence before
  changing the runtime in Phase 2. Phase 2 was started under §103 and continued
  through row 209 under §104; the root facade now exposes `internal/gofirst`.
  Rows 201–209, Phase 3 rows 301–307, Phase 4 rows 401–425, Phase 5 rows
  501–527 and Phase 6 row 601 have recorded local acceptance (§104–108).
  GF-602/603 remain OPEN for the complete D-078 matrix/durability;
  GF-604 awaits R5 evidence and the owner's publication decision. Owner §112
  superseded §110's lab-only deferral: run diagnostics on THIS host and put
  two-host 10 Gb/s into backlog. Full raw/sort storage is separately blocked;
  short probes are not the complete campaign. Owner §113 requests TCP diagnosis,
  including controlled profiler/temporary tool overlays, NOT applying runtime
  fixes. Measured hotspots do not authorize a fix, default change or qualification.
  None of these starts/acceptances authorizes automatic commit/push or publication.
  Keep later rows OPEN/PARTIAL until their own full acceptance tests exist.
  This supersedes the older freeze only within the
  approved redesign; C++ changes, release and heavy performance runs remain separate.
- Architecture is frozen (2026-11-17). Public API, wire encoding, defaults and hard maxima change
  only with an owner decision. Additive changes (e.g. `WithClientOnRequestHandler`) also needed one.
- Phase Q work authorized so far is **software-only**: harnesses, tests, evidence tooling, docs.
  Heavy runs (stress, soak, extended fuzz, A/A, 10-pair qualification) need separate authorization.
- Keep the library stdlib-only; no new dependencies without approval.
- `gofmt`, `go vet`, race tests must pass; tests that are flaky must be fixed in tests, not hidden.

## Git / GitHub
- Branch from `main` (naming used: `feature/…`, `qual/…`, `docs/…`, `release/…`, `chore/…`),
  open a PR, run `make ci` locally on the PR head, record the result (SHA + output summary) in the
  PR and `.codex`, then merge. Never push directly to `main`.
- No GitHub Actions CI (DECISION_LOG §94). `main` protection requires a PR but no status checks.
- Never create/move/delete release tags. `v1.0.0` and `v1.0.0-rc.1` are immutable.
- Branch deletion only after verifying that unique source/docs exist on `main` (exact-SHA guard).

## Evidence and status language
- Record exact SHAs, commands and counts. "PASS" only with evidence.
- Keep partial results `OPEN`, `INCONCLUSIVE`, `DRIFT-INCONCLUSIVE`, `NOT_MEASURED`; flags such as
  `baseline_approved=false`, `continuous_interval_bound_proved=false` stay false until proven.
- Synthetic tests never imply host/reference qualification. No numeric SLA or baseline is approved;
  Performance Gate is DISABLED.
- After each step: add a dated entry at the **top** of `.codex/HANDOFF.md`, update checkboxes and
  evidence in `.codex/TASKS.md`, decisions in `.codex/DECISION_LOG.md`, and link new design/evidence
  docs from `.codex/README.md`. New docs are named `NETA_GO_<TOPIC>_<YYYY-MM-DD>.md`.
