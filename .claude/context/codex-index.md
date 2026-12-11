# Guide to `.codex/` (mostly Persian prose + English terms)

Start with: `README.md` (index) → top of `HANDOFF.md` (latest status) → `TASKS.md` (checkboxes)
→ `DECISION_LOG.md` (binding decisions §1–§93). HANDOFF/TASKS/DECISION_LOG are large (≈200 KB);
read them with `grep -n '^#'` and targeted `sed -n` ranges rather than whole.

Layout (since 2026-12-11, §93): the four living files stay in `.codex/`; dated reports live in
`.codex/archive/{design-2026-11,release-v1.0,phase-q,rev-2026-12}/`. The table below names files
without their folder: `ls .codex/archive/*/` or `find .codex -name 'NAME*'` locates them.

| Topic | Files |
|---|---|
| Origin / Pinex compatibility | `SERVER_REVIEW_2026-11-16`, `PINEX_GO_PORT_TASKS_2026-11-16`, `PINEX_WIRE_PROTOCOL_2026-11-16` |
| API & config design | `NETA_GO_PUBLIC_API_001_DESIGN`, `NETA_GO_PUBLIC_API_CONFIG_DESIGN`, `NETA_GO_API_001B_FORCED_CLOSE…`, `NETA_GO_API_002_LIFECYCLE…`, `NETA_GO_API_003_MODULE…`, `NETA_GO_API_004_CONFIGURATION_CONTRACT` |
| Performance / resources / workers | `NETA_GO_PERFORMANCE_CONTRACT`, `NETA_GO_PERF_002_003_API_001B_DESIGN`, `NETA_GO_RESOURCE_ADMISSION_DESIGN`, `NETA_GO_WORKER_CAPACITY_RESOURCE_ACCOUNTING_DESIGN` |
| Architecture freeze | `NETA_GO_ARCHITECTURE_FREEZE_DECISION_REGISTER`, `NETA_GO_ARCHITECTURE_FREEZE_AND_IMPLEMENTATION_ROADMAP`, `IMPLEMENTATION_AUTHORIZATION_2026-11-17` |
| Phase 2–9 implementation reports | `NETA_GO_PHASE_{2..9}_*` |
| Protocol versioning | `NETA_GO_SESSION_PROTOCOL_VERSIONING_DESIGN`, `NETA_GO_PROTOCOL_V2_POSTMERGE_REQUALIFICATION` |
| QA-001..009 | `NETA_GO_QA001_*`, `NETA_GO_QA004_*`, `NETA_GO_QA005_*` (memory ownership, overlays, V13–V19 evidence), `NETA_GO_QA009_MUTATION_FUZZ_CI`, `NETA_GO_QA_004_005_007_APPROVED_CONTRACTS` |
| Development examples (Phase D) | `NETA_GO_DEVELOPMENT_FIRST_EXAMPLES_BACKLOG`, `NETA_GO_DEV_0{1..5}_*`, `NETA_GO_DEV_READY_FOR_QUALIFICATION` |
| Release | `PRERELEASE_TAG_APPROVAL_2026-11-20`, `GA_RELEASE_APPROVAL_2026-11-20`, `GA_RELEASE_VERIFIED_2026-11-20`, `NETA_GO_MAIN_BRANCH_PROTECTION_APPLICATION`, `NETA_GO_REPOSITORY_HYGIENE` |
| Phase Q plan | `NETA_GO_PHASE_Q_PARALLEL_EXECUTION_PLAN`, `NETA_GO_PHASE_Q_EXECUTION_BACKLOG`, `NETA_GO_PHASE_Q_HOST_MEMORY_ADMISSION_SPEC` |
| Phase Q host / A/A policy | `NETA_GO_QENV_AA_ADMISSION_DECISION`, `…_EQUIVALENCE_POLICY`, `…_ORDER_DRIFT_POLICY` |
| Phase Q ORD-EVID tooling | `NETA_GO_ORD_*` (report-only model, line observer, time uncertainty/enclosure, telemetry fail-closed, overhead, sampling cadence, strict JSON) |
| Phase Q correctness harnesses | `NETA_GO_QCOR02_BOUNDED_HARNESS`, `NETA_GO_QCOR03_*`, `NETA_GO_QCOR04_LIVE_INTEROP_EVIDENCE` |
| Audits | `NETA_GO_SENIOR_CODE_AUDIT_2026-11-18`, `NETA_GO_TEST_AUTOMATION_2026-11-17` |
