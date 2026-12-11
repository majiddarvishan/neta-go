# neta-go

**neta-go** is a Go library for TCP messaging with asynchronous callbacks, bounded queues, request/response correlation and configurable per-Session concurrency.

It provides Client, Server and Session APIs without requiring applications to manage framing, connection readers/writers or callback worker pools.

## Features

- TCP Client and Server with a Bind handshake, graceful Unbind and explicit Close.
- Request/Response and one-way messages using raw byte payloads.
- Bidirectional Sessions with Client and Server inbound Request callbacks (`WithClientOnRequestHandler` / `WithServerOnRequestHandler`).
- Nonblocking queue admission with configurable Session and owner resource budgets.
- Separate bounded Application, Completion and OnClose callback workers.
- Optional Client reconnect without automatic message replay.
- Configurable idle-only Enquire Link and operation deadlines.
- Immutable, Session-scoped V1/V2 wire selection; **V2 is the default**.

## Install

```bash
go get github.com/majiddarvishan/neta-go/v2
```

```go
import neta "github.com/majiddarvishan/neta-go/v2"
```

Requires Go **1.23+**; no third-party dependencies. The `v2` module (unreleased; see
[CHANGELOG](CHANGELOG.md)) removes `Session` from the Server API: a Server addresses each connection by its
Bind SystemID. The wire format is unchanged. `v1.1.0` is the latest tagged release; full Phase Q performance and retained-memory qualification is still
pending and no throughput/latency/memory SLA is claimed ([release notes](docs/releases/RELEASE_V1.1.0_NOTES.md)).

## Quick start

```go
var server *neta.Server
server, _ = neta.NewServer(
	neta.WithServerListenAddress("127.0.0.1:2775"),
	neta.WithServerOnRequestHandler(func(systemID string, req neta.Request) {
		_ = server.SendResponse(req, append([]byte("echo: "), req.Payload...), neta.StatusOK)
	}),
)
_ = server.Start()
defer server.Stop(context.Background())

client, _ := neta.NewClient(
	neta.WithClientAddress("127.0.0.1:2775"),
	neta.WithClientSystemID("quick-start"),
)
defer client.Stop(context.Background())

ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
_ = client.Connect(ctx)
resp, err := client.Request(ctx, []byte("hello")) // resp.Payload == "echo: hello"
```

The full, tested version is [example_quickstart_test.go](example_quickstart_test.go). Beyond
the synchronous `Request`:

- `client.SendRequest(payload, completion)` — asynchronous Request with a Completion callback.
- `client.SendNoWait(payload)` — one-way message; `SendRequestOwned` / `SendNoWaitOwned` skip the payload copy.
- `server.SendRequest(systemID, payload, completion)`, `server.SendNoWait(systemID, payload)`,
  `server.Request(ctx, systemID, payload)` — send to one connection by its Bind SystemID.
- `server.Connections()` / `server.Connection(systemID)` — read-only info about connected peers;
  `server.CloseConnection(systemID)` / `server.UnbindConnection(ctx, systemID)` — end one connection.
- `Stats()`, `WithClientLogger` / `WithServerLogger` (any `neta.Logger`: `*slog.Logger` or your own adapter), `WaitCallbacks(ctx)` — observability and shutdown.
- `WithClientDialer` / `WithServerListener` — TLS or other transports.

Most applications need only a handful of options; see [which options do I need?](docs/CONFIGURATION.md#which-options-do-i-need).

> Upgrading from v1: change the import to `/v2`; Server handlers now receive the SystemID
> (`func(systemID string)`, `func(systemID string, req Request)`,
> `func(systemID string, cause error, diagnostics SessionDiagnostics)`); reply with
> `server.SendResponse(req, payload, status)`; replace `server.Session`/`Sessions` with
> `Connection`/`Connections` and the systemID send methods. The Client API is unchanged.

Runnable programs:

```bash
go run ./examples/server -listen 127.0.0.1:2775
go run ./examples/client -addr 127.0.0.1:2775 -system-id neta-example-client
```

## Session protocol versions

Both versions use the same 10-byte Frame Header and Stream payload representation. Each Session fixes its version once.

| | V1 | V2 (default) |
|---|---|---|
| Bind body | BindType + SystemID + terminating NUL | BindType + SystemID, no terminator |
| Maximum SystemID | 19 bytes | 20 bytes |
| Header / Stream | Unchanged | Unchanged |

Choose V1 explicitly when connecting to a V1-only peer:

```go
client, err := neta.NewClient(
    neta.WithClientAddress("127.0.0.1:2775"),
    neta.WithClientSystemID("example"),
    neta.WithClientSessionOptions(neta.WithProtocolVersion(neta.ProtocolVersionV1)),
)
```

A default V2 Server accepts V1 or V2 Bind requests and replies using the detected version. A V1-only Server rejects V2. There is no automatic fallback or version-negotiation exchange. `Session.ProtocolVersion()` returns the effective version.

See the [wire protocol reference](docs/PROTOCOL.md) for the full Frame structure, commands, boundaries and version semantics.

The [example guide](examples/README.md) covers CLI/JSON configuration, concurrent Client/Server workloads, reconnect, explicit V1 and Diagnostics.

For multiple connected peers and application-selected routing, see the [generic peer-router Server example](examples/server-peer-router/README.md) and [paired bidirectional Client](examples/client-peer-router/main.go). Both Client and Server can now handle and respond to inbound Requests.

## Development

```bash
make verify       # format, vet, unit tests and race detector
make smoke        # coverage and paired Client/Server example smoke
make perf-smoke   # short benchmark
make benchmark    # full benchmarks, profiling and memory soak
make soak         # memory stability soak (NETA_SOAK_SECONDS=300..600)
```

Generated logs and profiles live in ignored `artifacts/` directories.

## Documentation

- [Documentation index and current status](docs/README.md)
- [Public API](docs/API.md)
- [Configuration](docs/CONFIGURATION.md)
- [Lifecycle and callbacks](docs/LIFECYCLE.md)
- [Wire protocol](docs/PROTOCOL.md)
- [Go and platform support](docs/SUPPORT.md)
- [Performance qualification methodology](docs/PERFORMANCE_QUALIFICATION.md)
- [Release readiness and pending approval gates](docs/RELEASE_READINESS.md)
- [Changelog](CHANGELOG.md)
- [Implementation tasks](.codex/TASKS.md)

## Status and license

`v1.1.0` is the current release; Phase Q qualification is in progress ([status](docs/README.md)).

Licensed under [Apache-2.0](LICENSE), Copyright 2026 Majid Darvishan. Commercial and proprietary use is permitted subject to the license conditions.
