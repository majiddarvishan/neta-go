# cluster: many Clients, several Servers, high load

Two programs in one module, sharing config, logging and load code:

| Program | What it does |
|---|---|
| [`server`](server/main.go) | Many Clients connect and send Requests; the server answers each one (echo or a 2-byte ack). From its console it can also send a Request to **one chosen Client by SystemID** and print the answer, or push high load to that Client. |
| [`clients`](clients/main.go) | A fleet of Clients spread over several servers. The config (or the console) chooses **which Clients send**. Every Client also answers Requests its server sends to it. |

Both are configured with [goconfig](https://github.com/majiddarvishan/goconfig) (JSON + JSON
Schema; invalid configs are rejected at start) and take a logger from the config: `fluxlog`
(through an adapter), `slog` or `none`. With `"library": true`, application handlers also
log transport lifecycle/internal-error events. The Go-first library has no Logger dependency.

This is a separate Go module (it needs `goconfig`, `fluxlog` and `zerolog`; the library itself has
no dependencies). It uses the library from this repository through a `replace` directive.

## Run

```bash
cd examples/cluster
go run ./server -config config/server-a.json     # terminal 1, 127.0.0.1:2775
go run ./server -config config/server-b.json     # terminal 2, 127.0.0.1:2776
go run ./clients -config config/clients.json     # terminal 3
```

`config/clients.json` connects `client-1`, `client-2` to server `a` and `client-3`, `client-4` to
server `b`. Its `load` section makes `client-1` and `client-3` send as fast as allowed for 30 s
(`"rate": 0`, 256 Requests in flight each). Each program logs throughput and latency
percentiles every `stats_interval`.

Console commands (type `help`):

```text
server:   list | send <system-id> <text> | load <system-id> <count> <inflight> [rate] [size] | stats
clients:  list | send <client> <text> | load <client[,client]|all> <count> <inflight> [rate] [size]
          rate <n>  (changes /load/rate live through goconfig; the schema rejects bad values) | stats
```

## Performance notes

- Sending is asynchronous (`RequestAsync` with a Completion callback) with a bounded number of
  Requests in flight per sender, so one sender keeps the connection busy without a goroutine per
  Request. `rate` paces a sender; `0` means as fast as the library admits.
- One payload buffer is shared by all sends; `RequestAsync` copies it at admission, so it can
  be reused once that call returns. No allocation-count claim is made for the new engine.
- `ErrCapacity` reports backpressure from the library's bounded resources. The load
  generator pauses briefly and retries (counted as `backpressure`), so memory never grows.
- **Responses must not be dropped.** Responses and server-pushed Requests share a connection's
  outgoing queue. If the handler gave up on a full queue, the peer would wait until its request
  timeout. Both handlers retry `Reply` for up to 1 s on backpressure. In the end-to-end
  test, dropping instead of retrying failed 5 of 10 runs.
- Latency is recorded in a lock-free histogram (two atomic adds per sample), so many completion
  workers record without sharing a lock.
- Tune `session.application_concurrency` (parallel handlers per connection),
  `session.max_outstanding_requests` (≤ 512), `session.max_outgoing_frames` and `workers` in the
  config. The schema documents the allowed ranges.

Historical measurements on the reference runtime (one development machine, loopback; advisory
only) reached about 240,000 Requests/s from two senders with 256 B payloads, and 140,000 Requests/s
when pushing to one Client. These are not measurements or acceptance evidence for the Go-first engine.

## Test

```bash
go test -race ./...
```

`internal/e2e` starts two servers and four Clients in one process. Two Clients each send 20,000
Requests while a server pushes 10,000 Requests to a third Client. The test checks that nothing is
lost, that the live rate change is applied and that bad configs are rejected.
