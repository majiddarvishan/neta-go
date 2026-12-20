# neta-go v1.3.0

Install with `go get github.com/majiddarvishan/neta-go@v1.3.0`. Go 1.23 or newer.

- `WithRejectOverloadedRequests()` is off by default. When the per-session inbound frame count is full, an opted-in receiver drains a refused request without running its handler. Other resource limits retain their prior behavior.
- `StatusBusy` (`0xFE`) is reserved for header-only transport refusals. Applications using that byte must change their status before upgrading. Both public response paths reject it. A malformed Busy frame is a protocol error. Bind does not negotiate this extension; enable it only for peers that understand it.
- Up to 128 Busy responses per session may wait for the writer. Exhaustion can leave a requester without a reply. Timeouts are not proof of refusal. The transport does not retry automatically.
- Session, Client and Server stats include frame-limit refusals and Busy replies sent, dropped and received.
- `Request.Connection()` pins a Server push or close to the originating connection instead of following SystemID reuse. Continue to answer a request through `Server.SendResponse(req, payload, status)`.

The default frame layout is unchanged. The local Go, race, smoke and C++ golden checks are correctness evidence, not a latency, memory or throughput guarantee.
