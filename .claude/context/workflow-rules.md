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
