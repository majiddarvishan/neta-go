# neta-go status

_Last updated: 2026-12-10. This is the single short status page; details live in `.codex/`._

| Area | State |
|---|---|
| Release | `v1.0.0` (official, immutable tag). Next minor release not yet authorized. |
| Qualification (Phase Q) | In progress. Performance Gate DISABLED; no numeric SLA or baseline approved. |
| Unreleased work | REV improvement backlog (performance, usability, security, quality) on branch `feature/rev-improvements-2026-12-10`, pending PR review. Phase Q owned-buffer overlay ported to this runtime (V20, REV-Q05; diagnostic only). |
| Wire format | Unchanged; compatible with Pinex / neta-cpp 1.5.0 (V1 and V2, V2 default). |
| Required CI | `Go`, `Verify Go wire codec against pinned Pinex C++ 1.5.0`. Advisory: `Static analysis`. |

Where to look:

- Open work: [`.codex/TASKS.md`](.codex/TASKS.md)
- Decisions: [`.codex/DECISION_LOG.md`](.codex/DECISION_LOG.md)
- Latest handoff: top of [`.codex/HANDOFF.md`](.codex/HANDOFF.md)
- Architecture/performance/usability review: [`.codex/NETA_GO_ARCHITECTURE_PERFORMANCE_USABILITY_REVIEW_2026-12-10.md`](.codex/NETA_GO_ARCHITECTURE_PERFORMANCE_USABILITY_REVIEW_2026-12-10.md)
- Changes: [`CHANGELOG.md`](CHANGELOG.md)
