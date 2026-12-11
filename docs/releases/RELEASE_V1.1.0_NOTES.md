# neta-go v1.1.0

**Release type: minor release, owner-authorized 2026-12-11 ([DECISION_LOG §92](../../.codex/DECISION_LOG.md)).**

```bash
go get github.com/majiddarvishan/neta-go@v1.1.0
```

## Compatibility

- **Additive public API only.** Code written for `v1.0.x` compiles unchanged.
- **Wire format unchanged** — V1 and V2 byte-identical, compatible with Pinex / neta-cpp 1.5.0.
- **Defaults unchanged**, except that the new optional features below are off unless configured.
- Go 1.23+, no third-party dependencies (the `examples/custom-logger` module is separate).

## Highlights

- Synchronous `Session.Request(ctx, payload)` / `Client.Request`; Client send methods; Server
  lookup by SystemID; ownership-transfer sends (`SendRequestOwned`, `SendNoWaitOwned`).
- Pluggable transports (`WithClientDialer`, `WithServerListener`) for TLS and Unix sockets.
- Observability: `Stats()` on Session/Client/Server and a `Logger` interface accepted by
  `WithClientLogger` / `WithServerLogger` (`*slog.Logger` directly, any other logger via an adapter).
- `WaitCallbacks` for graceful shutdown; optional per-IP Pre-Bind limit.
- Lower per-message cost: batched `writev`, buffered reads, 21 → 7 allocations per Request/Response,
  less lock contention.

Full list: [CHANGELOG](../../CHANGELOG.md).

## Performance evidence (advisory, not an SLA)

Owner target-workload run (REV-Q06; i5-12400, loopback, Client and Server in one process): 100,000
messages/s total, 1 KiB payload, one-way latency p99 **193 µs** (1 Session), **262 µs** (10),
**430 µs** (100) against a 2 ms budget. A single Session carrying this rate should raise
`WithMaxOutstandingRequestsPerSession` (default 128) to 512. A real two-host 10 Gbps run has not
been performed. Phase Q qualification remains open; the Performance Gate stays disabled.
