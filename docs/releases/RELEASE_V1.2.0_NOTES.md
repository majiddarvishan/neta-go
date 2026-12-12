# neta-go v1.2.0

**Release type: owner-authorized 2026-12-13 ([DECISION_LOG §99](../../.codex/DECISION_LOG.md)).**
**Breaking change to the Server API.** The library had no external users, so the change was made in
place (§97). The tag is `v1.2.0` and not `v2.0.0` because Go requires a `/v2` module path for
v2+ tags.

```bash
go get github.com/majiddarvishan/neta-go@v1.2.0
```

## What changed

- The Server API no longer exposes `Session`. Each connection is addressed by the SystemID the Client
  sent in its Bind:
  - `server.SendRequest(systemID, …)`, `SendRequestOwned`, `SendNoWait`, `SendNoWaitOwned`,
    `Request(ctx, systemID, …)`
  - `server.SendResponse(req, payload, status)` always answers on the connection that delivered
    `req`, never on a newer connection that reconnected with the same SystemID.
  - `Connection` / `Connections` (`ConnectionInfo`), `ConnectionDiagnostics`, `CloseConnection`,
    `UnbindConnection`.
  - Handlers: `func(systemID string)`, `func(systemID string, req Request)`,
    `func(systemID string, cause error, diagnostics SessionDiagnostics)`.
  - New errors `ErrUnknownConnection`, `ErrForeignRequest`.
- Unchanged: the Client API, the wire format (compatible with Pinex / neta-cpp 1.5.0) and the defaults.
- The implementation now lives in `internal/core` behind a generated facade (`neta.go`). The import
  path stays the same.
- New example module `examples/cluster`: a server answering many Clients and pushing load to one
  chosen Client, plus a Client fleet over several servers. It uses goconfig, a pluggable logger and
  is designed for high load.

Full list: [CHANGELOG](../../CHANGELOG.md).

## Upgrading from v1.1.0

Server code only. Change the handler signatures to take `systemID`, reply with
`server.SendResponse(req, …)`, and replace `server.Session` / `Sessions` with `Connection` /
`Connections` and the SystemID send methods.

## Evidence

Local `make ci` (verify, smoke, pinned C++ wire compatibility) on the release commit; no GitHub CI
(§94). Performance figures in the examples are advisory: there is no SLA, the Performance Gate stays
disabled and Phase Q qualification is still in progress.
