# neta-go architecture

## Current Go-first branch (2026-12-28; §102–106)

Root `neta.go` is generated from **`internal/gofirst`**, not `internal/core`.
`api.go` defines typed public role configs and generation-bound Connection/Reply/Token.
`bind_*` and `connection_owner.go` own admission, Bind, identity, Listener and bounded
OnBound/OnClose delivery. `message_state/output/reader/dispatch` provide bounded message
paths and independent completion dispatch; `message_timers.go` is separate from the
writer. `message_stop/reconnect` supply the lifecycle paths exercised by Phase 2.
The facade generator and examples consume the new API. Phase 4 is IN_PROGRESS:
`message_internal.go` provides safe frame-local/Accept/Reply recovery boundaries and
independent Lifecycle reports, not a blanket recovery of partially mutated shared
state. Report saturation, producer bounds and Stop independence are not accepted.
Phase 2 and Phase 3 acceptance is complete; the Busy lane uses a bounded sequence-only
ring with separate queued / in-flight credit lifetimes. All 56 Phase 4–6 rows remain
open. See `.codex/TASKS.md` and the Phase 4 progress report.

## Historical released engine map (2026-12-11; §95)

The map below describes the unchanged reference engine under `internal/core`, not
this branch's public facade or its new defaults. Generate the current facade from
`internal/gofirst` with `go generate ./...`.

## Layout

```
neta.go (root)              package neta, GENERATED: package docs (from internal/facadegen/
                            package_doc.txt) + aliases, re-exported values and forwarding funcs
                            for every exported name of internal/core; `go generate ./...`;
                            TestFacadeUpToDate (internal/facadegen) guards it
example_quickstart_test.go  README quick start, compiled/run by go test, shown as package example
internal/core/              the whole engine and its package-internal tests (package core)
internal/facadegen/         generator for neta.go (+ cmd/facadegen, package_doc.txt, drift test)
internal/wire/              frame/PDU codec, sequence generator, V1/V2 Bind, fuzz targets
examples/ (14 commands)     client, server, *-config, *-concurrency, *-reconnect, *-v1,
                            *-bind-validator, *-diagnostics, *-peer-router; examples/config/*.json
test/interop/               neta_cpp_peer.cpp — live C++ peer for interop CI
testdata/neta-cpp-1.5.0/    pinned C++ golden fixture (golden.cpp / golden.txt) + source snapshot
scripts/ci/                 ci-check.sh, wire-compat.sh, performance.sh, example-smoke.sh,
                            examples-dev-smoke.sh, local-final-validation.sh (no GitHub CI since §94)
scripts/phaseq/             phase-q-*.sh, qa005_*.sh/.py (+ test_qa005_*.py) — Phase Q evidence tooling
scripts/campaign/           rev_server_campaign.sh, target_workload.sh (owner server runs)
docs/                       API, CONFIGURATION, LIFECYCLE, PROTOCOL, PERFORMANCE_QUALIFICATION,
                            RELEASE_READINESS, SUPPORT, releases/, performance-baselines/
.codex/                     TASKS, DECISION_LOG, HANDOFF, README; dated reports in archive/
```

## Root package files

| File | Responsibility |
|---|---|
| `internal/facadegen/package_doc.txt` | package contract (admission ≠ delivery, payload ownership, callback model) |
| `neta.go` (root) | generated public facade; edit `internal/core`, then `go generate ./...` |
| *(all files below are in `internal/core/`)* | |
| `client.go`, `client_connect.go`, `client_lifecycle.go` | `NewClient`, `Connect` (dial + Bind), reconnect supervisor (full-jitter backoff, no replay), `CurrentSession`, `Stop` |
| `server.go`, `server_lifecycle.go` | `NewServer`, `Start`/accept loop, pre-Bind admission, BindValidator slots, SystemID uniqueness maps, `Stop` |
| `server_api.go` | v2 Server API without Session: send by SystemID, `SendResponse(req)` via hidden `Request.origin`, `Connection(s)`, `CloseConnection`/`UnbindConnection` (§96) |
| `session.go` | public Session API: `SendRequest`, `SendNoWait`, `SendResponse`, `Unbind`, `Close`, `Done`, `Err`, `ProtocolVersion` |
| `session_internal.go`, `session_transport.go`, `session_control.go` | Reader/Writer loops, control loop (deadlines, Enquire Link, Unbind, request timeouts), teardown |
| `worker_scheduler.go` | owner-scoped Application / Completion / OnClose worker pools; fair round-robin between Sessions; idle retirement |
| `resource_ledger.go`, `resource_charges.go` | Session + owner budgets (queued bytes/frames, retained bytes, request credits, OnClose event credits) |
| `config.go`, `options.go` | immutable config, defaults, hard maxima, validation; `With...` functional options |
| `stats.go`, `callback_wait.go` | (REV branch) `Stats()` snapshots; `WaitCallbacks(ctx)` drain |
| `types.go`, `state.go`, `errors.go`, `diagnostics.go` | public types, `SessionState`, `ConfigError`/`OperationError` + sentinels, callback-panic diagnostics |

## Runtime model (key contracts)

- `SendRequest`/`SendNoWait` success = **local queue admission only**, not peer delivery.
  `SendRequest` always settles exactly once via `CompletionHandler` (response, timeout, close).
- Outgoing payloads are copied at admission; incoming payloads are owned by the application.
- User callbacks never run inline on Reader/Writer; three class-isolated bounded pools
  (Application, Completion, OnClose). Per-Session callback concurrency default 1 (ordered).
- Admission is nonblocking; over-budget → error, never unbounded buffering.
- `Stop` is terminal and idempotent; `Session.Done` = internal teardown, not user-callback drain.
- Client reconnect is optional (`WithAutoReconnect`) and never replays messages.
- Bind handshake is **not authentication**; servers can supply `WithBindValidator`.

## Wire protocol (docs/PROTOCOL.md)

10-byte big-endian header: Length(4, total incl. header) | Command(1) | Status(1, 0x00 ok/0xFF fail) |
Sequence(4, nonzero). Max frame 1 MiB. Commands: Bind 0x01/0x81, Stream 0x02/0x82,
Unbind 0x03/0x83, Enquire Link 0x04/0x84. Bind body = BindType(0 uni, 1 bi) + SystemID;
**V1** adds trailing NUL, SystemID ≤ 19 bytes; **V2 (default)** no NUL, ≤ 20 bytes.
Version fixed per Session; default V2 server accepts V1 or V2 Bind; no negotiation/fallback.

## Selected defaults (internal/core/config.go)

Timeouts: request/frame-assembly/connect/bind/pre-bind/write 30s, unbind 10s, Enquire Link idle 30s
(0 disables) + response 10s, worker idle grace 30s. Session: 4 MiB queued in/out, 256 frames,
128 outstanding requests, 16 MiB retained app/completion bytes. Owner: workers = 4×/2×/1× GOMAXPROCS
(app/completion/onclose; min 4/2/2; capped at 128/64/32 for ≥32 procs), 32768 requests,
512 MiB app / 256 MiB completion retained bytes. Server: 1024 bound sessions, 128 pending pre-bind,
256 MiB / 65536 aggregate queued frames.

## REV branch changes (not in v1.0.0)

Writer batches frames with `net.Buffers` (≤64 frames / 64 KiB); Reader uses a 16 KiB `bufio.Reader`;
Request deadlines are an intrusive admission-ordered list (control loop checks only the head);
typed `callbackTask` + embedded callback lanes (7 allocs/op RR). New API: `Session/Client.Request(ctx)`,
`Client.SendRequest/SendNoWait`, `Server.Session/Sessions`, `Send*Owned`, `WithClientDialer`,
`WithServerListener`, `WorkerLimits` + grouped options, `Stats()`, `With*Logger(*slog.Logger)`,
`WaitCallbacks`, `WithServerMaxPendingPreBindSessionsPerIP`, `StatusOK/StatusFailed`, `ErrNilHandler`.
