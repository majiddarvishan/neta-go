# neta-go status

_Last updated: 2026-12-13. This is the single short status page; details live in `.codex/`._

| Area | State |
|---|---|
| Release | `v1.2.0` (owner-authorized 2026-12-13, DECISION_LOG §99): Server API without `Session`, addressed by SystemID (breaking, no users yet, §97). Earlier immutable tags `v1.1.0`, `v1.0.1`, `v1.0.0`, `v1.0.0-rc.1`. |
| Qualification (Phase Q) | In progress. Performance Gate DISABLED; no numeric SLA or baseline approved. |
| Recent work | `examples/cluster` (server + client fleet, goconfig, pluggable logger, high load; §98). REV improvement backlog released in `v1.1.0`. Owner target workload (100k msg/s, 1 KiB, ≤100 Sessions) measured on loopback: one-way p99 193–430 µs vs a 2 ms budget (advisory, REV-Q06). |
| Wire format | Unchanged; compatible with Pinex / neta-cpp 1.5.0 (V1 and V2, V2 default). |
| Pre-merge gate | Local `make ci` (verify + smoke + pinned C++ wire compatibility). GitHub Actions CI removed 2026-12-11 (DECISION_LOG §94). |

Where to look:

- Open work: [`.codex/TASKS.md`](.codex/TASKS.md)
- Decisions: [`.codex/DECISION_LOG.md`](.codex/DECISION_LOG.md)
- Latest handoff: top of [`.codex/HANDOFF.md`](.codex/HANDOFF.md)
- Architecture/performance/usability review: [`.codex/archive/rev-2026-12/NETA_GO_ARCHITECTURE_PERFORMANCE_USABILITY_REVIEW_2026-12-10.md`](.codex/archive/rev-2026-12/NETA_GO_ARCHITECTURE_PERFORMANCE_USABILITY_REVIEW_2026-12-10.md)
- Changes: [`CHANGELOG.md`](CHANGELOG.md)
