# Changelog

Notable neta-go changes are recorded here.

## v1.3.0 — 2026-12-20

- Opt-in bounded overload refusals on both roles. `0xFE` is reserved for
  bodyless transport Busy replies, not application use. No automatic replay.
- Session and lifetime overload counters. `Request.Connection()` pins Server
  pushes and closes to the original connection across SystemID reuse.

## v1.2.0 — 2026-12-13 (breaking: Session removed from the Server API)

The library has no external users yet, so this changes the Server API in place: no `/v2` module
path, no compatibility layer. The wire format, defaults and the Client API are unchanged. Owner
decisions: DECISION_LOG §96, §97; release §99. It is tagged `v1.2.0` and not `v2.0.0` because Go
requires a `/v2` module path for v2+ tags (§97).

### Breaking changes (Server only)
- Server handlers receive the Bind SystemID instead of `*Session`:
  `WithServerOnBoundHandler(func(systemID string))`,
  `WithServerOnRequestHandler(func(systemID string, req Request))`,
  `WithServerOnCloseHandler(func(systemID string, cause error, diagnostics SessionDiagnostics))`.
- `Server.Session(systemID)` and `Server.Sessions()` are removed; use `Connection` / `Connections`.
- Reply to an inbound Request with `server.SendResponse(req, payload, status)`.

### Added
- `Server.SendRequest`, `SendRequestOwned`, `SendNoWait`, `SendNoWaitOwned`, `Request(ctx, …)` by SystemID.
- `Server.SendResponse(req, …)`: always answers on the connection that delivered `req`, never on a
  newer connection that reconnected with the same SystemID.
- `Server.Connection`, `Connections` (`ConnectionInfo` snapshot), `ConnectionDiagnostics`,
  `CloseConnection`, `UnbindConnection`.
- Errors `ErrUnknownConnection`, `ErrForeignRequest`.
- Example module `examples/cluster`: a server answering many Clients and pushing load to one
  chosen Client, plus a Client fleet over several servers; goconfig configuration, pluggable
  logger, high-load design and an end-to-end race test.

## v1.1.0 — 2026-12-11

REV improvement backlog (owner decisions §87–§92). Additive API only; wire format and defaults unchanged.
Benchmark figures are advisory measurements, not an SLA or baseline. Release notes:
[docs/releases/RELEASE_V1.1.0_NOTES.md](docs/releases/RELEASE_V1.1.0_NOTES.md).

### Added
- `Session.Request(ctx, payload)` and `Client.Request` — synchronous Request/Response.
- `Client.SendRequest` / `Client.SendNoWait` on the current Bound Session (`ErrNotBound` when disconnected).
- `Server.Session(systemID)` and `Server.Sessions()`.
- `SendRequestOwned` / `SendNoWaitOwned` — ownership-transfer sends without the payload copy.
- `WithClientDialer` (`DialFunc`) and `WithServerListener` — TLS, Unix sockets and custom transports.
- `WorkerLimits`, `WithClientWorkers` / `WithServerWorkers`, `WithClientWorkerIdleGrace` / `WithServerWorkerIdleGrace`.
- `Session.Stats`, `Client.Stats`, `Server.Stats`; optional `WithClientLogger` / `WithServerLogger`.
- `Logger` interface for user-supplied loggers (`*slog.Logger` works as is; other libraries via an adapter, see `examples/custom-logger` with fluxlog).
- `Client.WaitCallbacks` / `Server.WaitCallbacks` — wait for user callbacks to drain after Stop.
- `WithServerMaxPendingPreBindSessionsPerIP` — optional per-IP Pre-Bind limit (default disabled).
- `StatusOK`, `StatusFailed`, `ErrNilHandler`.
- Advisory `Static analysis` workflow (staticcheck, govulncheck).

### Changed (performance, no contract change)
- Writer batches ready frames into one `writev` with one write deadline.
- Buffered Reader (16 KiB); the Frame Assembly deadline is armed only when a frame is incomplete.
- Request deadlines kept in admission order: the control loop checks only the earliest one.
- Typed callback tasks, embedded callback lanes and co-allocated Request records: 21 → 7 allocations per Request/Response.
- Fewer lock acquisitions: combined ledger transactions and a lock-free `Session.State()`.
- Accept loop: capped exponential backoff for resource errors instead of the deprecated `Temporary()`.
- Internal: Session state grouped into sub-structs; QA-007 test files renamed by behavior.
- `controlLoop` takes `dispatchMu` only for expired deadlines; Completion/OnClose worker starts no
  longer take `dispatchMu` (REV-P09).

### Fixed
- Server "session closed" log record could be emitted after `Server.Stop` returned.

### Tests and tooling
- Open-loop target-workload latency harness `TestTargetWorkload` and `scripts/target_workload.sh`
  (REV-Q06); server campaign script `scripts/rev_server_campaign.sh`; Phase Q overlay ported (V20).

### Documentation
- Shorter README with a tested quick start; option tiers; TLS guide; Observability section; `STATUS.md`.

## v1.0.1 — 2026-11-22 (Phase Q qualification harness update)

Phase Q software-only harnesses and documentation; runtime and wire code identical to `v1.0.0`.

## v1.0.0 — 2026-11-20 (official release; qualification ongoing)

**Owner-approved official version** of the same runtime Go/wire source as `v1.0.0-rc.1`. Version and release documentation updated; no Go API, protocol, benchmark harness or test code changes. Features include callback-based Client/Server, bounded queues/resources, bidirectional Request handlers, Session V1/V2 (default V2) and 14 runnable examples.

**Qualification disclosure:** required Go and C++ CI gates passing on the official exact source SHA is a publishing prerequisite, **not** acceptance of Q-ENV-01, Q-COR-01/02/03/04, QA-004/005 or MEM-004/005/006. Retained-attributed memory, absolute performance SLA and numeric baseline are not approved; mandatory Performance Gate stays DISABLED. See [official release notes](docs/releases/RELEASE_V1.0.0_NOTES.md) and [parallel Phase Q plan](.codex/archive/phase-q/NETA_GO_PHASE_Q_PARALLEL_EXECUTION_PLAN_2026-11-20.md).

## v1.0.0-rc.1 — 2026-11-20 (integration release candidate)

**Status:** usable pinned API/integration snapshot for parallel applications; **not** a qualified production/performance GA release. Phase Q validation, canonical retained memory, numerical baseline and absolute SLA remain open.

### Added
- Callback-oriented TCP Client and Server API in the root `neta` package.
- Fixed 10-byte Frame Header, bounded 1 MiB total Frame codec and raw Stream payloads.
- Session lifecycle, Request/Response correlation, bounded callback scheduling and resource accounting.
- Client and Server examples and API, configuration, protocol and lifecycle documentation.
- `WithClientOnRequestHandler` for incoming Requests on bidirectional Client Sessions; response with the original Sequence via `SendResponse`. A nil handler retains the prior ignore behavior; non-nil is incompatible with one-way Client Bind.
- General-purpose `server-peer-router` and `client-peer-router` examples: bounded multi-peer routing with strict configuration and two-way Request/Response.
- Immutable per-Session `ProtocolVersion` selection (`V1` or `V2`), default V2, via `WithProtocolVersion` and `Session.ProtocolVersion()`.
- V2 Bind Request/Response bodies without trailing NUL and up to 20 SystemID bytes. V1 retains its NUL-terminated Bind and 19-byte maximum. Header and Stream formats remain unchanged.

### Documentation and tooling
- Purpose-based test, script, Makefile and benchmark workflow names.
- A neta-go wire protocol reference replaces the former external-compatibility guide.

### Release status
- **Published and independently verified** annotated Git tag `v1.0.0-rc.1`: tag-object `1e07c00f97b6243f932aba91c544f81b73e6fc9d` resolves to exact merge source commit `0bd50760a9200194f9ae0088d26751d0f6ee00c7`, with postmerge Go/C++ and tag-workflow SUCCESS ([decision/evidence](.codex/DECISION_LOG.md), §84; [tag source](https://github.com/majiddarvishan/neta-go/tree/v1.0.0-rc.1)).
- No **final** `v1.0.0` tag or GitHub Release is approved or created by this RC decision.
- Q-ENV-01, QA-004/005, MEM-004/005/006 and exact-SHA final qualification remain OPEN; Performance Gate DISABLED. See [parallel test plan](.codex/archive/phase-q/NETA_GO_PHASE_Q_PARALLEL_EXECUTION_PLAN_2026-11-20.md).
