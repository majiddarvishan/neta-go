# neta-go — Runnable Client/Server examples (14 commands)

All examples use the Go-first typed ClientConfig/ServerConfig API. Ten Phase-D independent stdlib-only commands demonstrate configuration, capacity, reconnect, V1, Bind policy and Diagnostics. Two additional general-purpose peer-router commands demonstrate strict configuration, multiple simultaneous bound peers, exact routing and bidirectional Request/Response. Run every command from repository root with Go 1.23+.

## Paired commands (terminal 1 = Server, terminal 2 = Client)

| Scenario | Start the Server | Then run the Client | Expected |
| --- | --- | --- | --- |
| Basic | go run ./examples/server | go run ./examples/client | Bind, echo Completion, one-way event, Ctrl-C Stop |
| Config CLI/JSON | go run ./examples/server-config -config examples/config/server.json | go run ./examples/client-config -config examples/config/client.json | Strict config with typed ClientConfig/ServerConfig and Completion |
| Bounded concurrency | go run ./examples/server-concurrency -max-bound 8 -app-workers 4 -app-concurrency 2 | go run ./examples/client-concurrent -count 16 -inflight 4 | Worker and Request credits bounded; correlated Completion |
| Reconnect | go run ./examples/server | go run ./examples/client-reconnect -window 60s | Bound generations and Connection() on abrupt transport loss, without replay |
| Demo Bind allowlist | go run ./examples/server-bind-validator -allow neta-client-config,neta-concurrent | go run ./examples/client-config -system-id neta-client-config | Accepted SystemID; unknown/duplicate IDs rejected |
| V1 only | go run ./examples/server-v1 | go run ./examples/client-v1 | NUL-terminated V1 Bind; reject default V2 clients |
| Multi-peer routing and bidirectional requests | go run ./examples/server-peer-router -config examples/config/server-peer-router.json | run two `./examples/client-peer-router` instances with `-system-id peer-east` and `peer-west` | Configured peers, route-to-Session selection, bounded Server-originated Request, real Client `Handlers.OnRequest` and matching Response |
| Diagnostics normal | go run ./examples/server-diagnostics | go run ./examples/client-diagnostics | Completion, Stats and OnInternalError |
| Diagnostics timeout | go run ./examples/server-diagnostics -drop-timeout-demo=true | go run ./examples/client-diagnostics -mode=timeout -timeout=500ms | Expected RequestTimeout Completion |
| Diagnostics Completion panic (opt in) | go run ./examples/server-diagnostics | go run ./examples/client-diagnostics -mode=panic | Application recovers its own Completion panic; library Stats remain separate |
| Diagnostics Server OnRequest panic (opt in) | go run ./examples/server-diagnostics -panic-on-request=true | go run ./examples/client-diagnostics -mode=server-panic | Server application recovers its own panic and returns StatusFailed |

Long-running Servers stop with Ctrl-C. The original basic Client also stays alive after its first Request until Ctrl-C. New example Clients have finite windows or Request deadlines. For ephemeral ports, start Server with -listen 127.0.0.1:0, copy the printed actual address to Client -addr.

## EX-C01/EX-S01 — optional JSON and CLI precedence

Sample configuration files: examples/config/client.json and examples/config/server.json. Both programs work without -config and do not override library defaults for unspecified fields.

~~~bash
go run ./examples/server-config -config examples/config/server.json -listen 127.0.0.1:2775 -max-bound 4
go run ./examples/client-config -config examples/config/client.json -addr 127.0.0.1:2775 -system-id cli-identity -protocol v2 -request-timeout 5s
~~~

Precedence is **explicit CLI flag > JSON field > library default**. File parsing rejects unknown fields and trailing JSON values; durations use Go time.ParseDuration, for example 5s or 250ms. Invalid version/identity/limits fail before Connect/Start. Flags are available with -h. No hot reload, additional dependency or exported configuration framework is used.

Client flags include -addr, -system-id, -bind-type (bi/uni), -protocol (v1/v2), connect/bind/Request/Write timeouts, -enquire-idle (0s disables), -auto-reconnect, -max-outstanding, -app-workers and -max-retained-app-bytes. Server flags include -listen, -protocol, Pre-Bind/Frame/Write timeouts, -max-bound, -max-pending-prebind, worker ceilings, -onclose-credits, -queue-bytes/-queue-frames, -app-concurrency and -max-incoming. All nonmandatory values inherit the library's documented defaults.

## EX-C02/EX-S03 — concurrency and capacity

client-concurrent launches no more than its -inflight worker count (1..32) and submits at most -count bounded Request jobs (1..1000). It waits for matching asynchronous Completion, validates Sequence/Status/echo and prints separate local-admission and terminal-result messages. Admission errors and RequestTimeout are failures, not silently successful deliveries. Server limits active callback workers, per-Session callback concurrency and owner-wide queued frame/byte budgets.

To demonstrate multiple simultaneously Bound Sessions, start server-concurrency, then launch two client-concurrent instances at the same time with **different** -system-id values.

## EX-C03 — reconnect without replay

Auto-reconnect is **opt-in**. It reacts to approved retryable transport failures, uses bounded jitter, observes OnBound/OnClose and changes of Connection(). A graceful peer Unbind is terminal, not a retry signal. For a real reconnect demo, run the Server as a compiled binary, terminate its process **abruptly**, restart it listening at the same address, and inspect the Client logs for a second Bound generation. The Client does not submit or replay any Requests. No guaranteed reconnect time or at-least-once claim is made.

## EX-S02 — BindValidator is not authentication

A nonempty demo SystemID allowlist is supplied via -allow; the library itself also prevents simultaneous duplicate bound SystemIDs. The sample does not prove a client's identity cryptographically and must not be deployed as a production authentication service. SystemID is an identity label, not a secret. V1 19-byte and V2 20-byte limits remain enforced by the protocol.

## EX-C04/EX-S04 — protocol versions

| | V1 | V2 (default) |
| --- | --- | --- |
| Bind | BindType + SystemID + NUL terminator | BindType + SystemID, no NUL |
| SystemID limit | 19 bytes | 20 bytes |
| Header and Stream | Fixed 10-byte header, unchanged | Fixed 10-byte header, unchanged |
| Peer choice | V1-only Server rejects a V2 Bind | Default V2 Server detects incoming V1/V2 Bind shape and responds in kind |

A Client must choose V1 explicitly with `ClientConfig{Version: neta.ProtocolV1}`. There is no automatic downgrade, negotiation frame or Header version field.

## EX-C05/EX-S05 — Completion, panic and shutdown

Safe default settings do not intentionally panic or omit responses. Use the explicit -mode=timeout Client with Server -drop-timeout-demo=true to demonstrate a terminal RequestTimeout callback. The opt-in -mode=panic and -panic-on-request=true demonstrations recover their own application panic in the same goroutine, as required by D-040. The library does not swallow user callback panics. Diagnostics examples print Stats and optional OnInternalError notifications; internal-error reports are not application panic records. The removed library panic-ring and byte-budget flags are rejected.

Client.Stop(ctx) and Server.Stop(ctx) wait for network shutdown, **not arbitrary user callbacks**. WaitCallbacks(ctx) is the independent callback join and must not be called from a callback waiting on itself. An unanswered incoming Stream can keep graceful Stop waiting until its initiating context is canceled or expires. No example is a reliable-delivery protocol.

## Generic peer router and two-way Requests

See [server-peer-router](server-peer-router/README.md) for a JSON/CLI Server with configurable route keys and a registry of Bound peers addressed by SystemID. Pair it with [client-peer-router](client-peer-router/main.go), which uses `Handlers.OnRequest` and responds with the incoming request's `Reply`; each side can originate Requests independently. These two commands are outside the historical twelve-command Phase-D validation matrix.

## Custom logger (separate module)

`examples/custom-logger` logs lifecycle and internal-error events from application handlers using a local logger interface; the library itself has no Logger dependency.
It is a **separate Go module** (it depends on [fluxlog](https://github.com/majiddarvishan/fluxlog),
and the root module keeps zero third-party dependencies), so it is not part of `./examples/...`
or the 14-command count above. It runs a Server and a Client in one process:

~~~bash
cd examples/custom-logger
go run . -logger=fluxlog   # fluxlog through the small fluxlogAdapter (fluxlog_adapter.go)
go run . -logger=slog      # *slog.Logger used by the application handlers
go run . -logger=none      # no logger: the library logs nothing (the default)
~~~

## Fast Development verification

~~~bash
bash scripts/ci/examples-dev-smoke.sh
~~~

The fast harness builds the original 12 Phase-D binaries, runs focused example unit tests (including V1-only rejection and duplicate/unknown Bind tests), checks twelve positive/negative Client/Server loopback pairs, and tests a real Client reconnect by killing and restarting the Server on the identical ephemeral port. Readiness, second Bound generation, cleanup and client deadlines are bounded and observable. Logs go to artifacts/examples-dev. It is **not** QA-004 P99, QA-005 matched Core/Full runs, 30-minute soak, stress/fuzz or Performance Gate qualification. scripts/ci/example-smoke.sh checks Completion, one-way event delivery and graceful Stop with the new API.

## Cluster under high load (separate module)

[cluster](cluster/README.md) holds two programs in one folder: a `server` that answers many Clients
and can send Requests to (or push load at) one chosen Client by SystemID, and a `clients` fleet
spread over several servers where you choose which Clients send. Both are configured with
[goconfig](https://github.com/majiddarvishan/goconfig) (JSON Schema validated, live `rate` change),
take a `fluxlog`/`slog`/`none` logger from the config, and are built for throughput: bounded
in-flight asynchronous Requests, backpressure handling and lock-free latency percentiles. Like
`custom-logger`, it is its own Go module (it needs third-party packages) and is not part of
`./...` or `make ci`; run `cd examples/cluster && go test -race ./...`.
