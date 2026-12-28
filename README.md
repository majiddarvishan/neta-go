# neta-go

**neta-go** is a stdlib-only Go library for bounded, callback-oriented TCP messaging.
It provides Client / Server / Connection APIs, a Bind handshake, request/response
correlation, one-way sends and owner-scoped callback workers. Go **1.23+** is required.

## Branch status: unreleased Go-first redesign

This branch exposes the approved **Go-first API**, not the released v1.3.0 API.
The immutable released comparison reference is `v1.3.0` at
`4ac9974e6a55fb84804657ee181d6f4ab324aa2f`. Installing the current release does not
install this branch's API. There is no legacy-API compatibility shim.

Implementation and local acceptance work follow the
[approved six-phase plan](design/IMPLEMENTATION-PLAN.fa.md) and
[canonical task tracker](.codex/TASKS.md). `OnInternalError` reports contained
internal incidents from safe Bind, Reader, Writer, Reply and Accept boundaries.
Reporting uses bounded source credits independent of OnClose; network Stop does
not wait for report callbacks. Application callbacks remain outside recovery.
Lifecycle/reconnect behavior through Phase 5 has passed local acceptance.
Phase 601 has local mixed-version/behavioral evidence. R5 two-host load,
durability and the publication decision remain open. Do not treat this branch as
a release candidate.

No throughput, latency or retained-memory SLA is claimed. Heavy R5 evaluation and
live C++ interoperability have not been performed for this redesign; the
Performance Gate remains **DISABLED**.

## Quick start (Go-first branch)

```go
server, err := neta.NewServer(neta.ServerConfig{
    ListenAddress: "127.0.0.1:2775",
    Handlers: neta.Handlers{OnRequest: func(req neta.IncomingRequest) {
        _ = req.Reply(append([]byte("echo: "), req.Payload...), neta.StatusOK)
    }},
})
if err != nil { /* handle configuration error */ }
if err := server.Start(); err != nil { /* handle listen error */ }

client, err := neta.NewClient(neta.ClientConfig{
    Address: "127.0.0.1:2775",
    SystemID: "quick-start",
    BindType: neta.BindUniDirectional,
})
if err != nil { /* handle configuration error */ }
ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
if err := client.Connect(ctx); err != nil { /* handle connection error */ }
resp, err := client.Request(ctx, []byte("hello"))
// resp.Payload == "echo: hello" on success.
```

Import `context`, `time` and `neta "github.com/majiddarvishan/neta-go"`.
The full, executable example, including error handling and shutdown, is
[example_quickstart_test.go](example_quickstart_test.go).

- `Request(ctx, payload, opts...)` waits for a correlated response.
- `RequestAsync(ctx, payload, done, opts...)` returns only local admission status;
  accepted work delivers one result through `func(Response, error)`.
- `SendOneWay(payload)` reports local admission, not peer processing or delivery.
- Server sends additionally take the destination `systemID`.
- `Connection()` / `Connection(systemID)` selects a generation-bound handle.
  An old handle, saved Reply or ResponseToken never targets its replacement.
- `req.ResponseToken()` and `SendResponse(token, payload, status)` support delayed
  responses on the original connection; the application prevents duplicate replies.
- `Session`, `OwnerLimits` and `Workers` configure independent bounded resources.
- `DialContext` / `Listener` support application-provided transports.
- `Stats()` provides snapshots; logging belongs to the application.

Client bidirectional mode is the zero value and requires `Handlers.OnRequest`.
Unidirectional Clients must omit that handler. Servers require it.
Outgoing payloads are copied at successful admission. There is no public
ownership-transfer send API. `WithMaxResponseBytes(n)` is a per-request option
with payload bounds `1..1048566`; omit it for the maximum frame budget.

Use a bounded context for `Stop(ctx)` and call `WaitCallbacks(ctx)` separately
from outside callbacks. A callback must never wait directly or indirectly for
itself. The application must recover its own callback panics in that callback's
goroutine; the library does not swallow them.

## Wire versions

Both versions use a 10-byte big-endian header and a maximum total frame of 1 MiB.
V2 is the default. V1 Bind SystemID has at most 19 bytes plus a terminating NUL;
V2 allows 20 NUL-free bytes. Sequence zero is invalid.

```go
client, err := neta.NewClient(neta.ClientConfig{
    Address: "127.0.0.1:2775", SystemID: "example",
    Version: neta.ProtocolV1, BindType: neta.BindUniDirectional,
})
```

A default Server accepts both versions. A V1-only Server rejects V2; there is no
automatic fallback. Busy is a bodyless transport rejection and requires explicit
peer agreement (`ClientConfig.BusyAgreed` / `ServerConfig.BusyPeers`), not merely
a successful Bind or matching version. Application Reply cannot emit StatusBusy.

## Examples and documentation

[Runnable example guide](examples/README.md) ·
[Approved API contract](design/PUBLIC-API.fa.md) ·
[Architecture](design/ARCHITECTURE.fa.md) ·
[Implementation status](.codex/TASKS.md) ·
[Migration and rollback](design/MIGRATION-AND-ROLLBACK.fa.md) ·
[R5 lab requirements](design/R5-LAB-RUNBOOK.fa.md)

```bash
go run ./examples/server -listen 127.0.0.1:2775
```

```bash
go run ./examples/client -addr 127.0.0.1:2775 -system-id neta-example-client
```

The documents under `docs/` describe the released reference unless explicitly
marked otherwise. Their old functional options / Session API are not the API of
this branch. Release notes and historical performance evidence remain unchanged.

## Development

```bash
make ci
```

This runs local formatting, vet, uncached unit/race tests, paired example smoke
and pinned C++ golden codec checks. Generated evidence belongs in ignored
`artifacts/`. Heavy benchmark, soak and R5 runs require separate authorization.
The old engine remains under `internal/core` for reference tests; root `neta.go`
is generated from `internal/gofirst` using `go generate ./...`.

## License

[Apache-2.0](LICENSE), Copyright 2026 Majid Darvishan.
