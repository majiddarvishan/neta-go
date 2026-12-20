# Public API Reference

Import path:

```go
import neta "github.com/majiddarvishan/neta-go"
```

The public API is intentionally contained in the root package `neta`. Wire codecs, transport loops, worker schedulers and resource ledgers are private implementation details.

## Construction

```go
func NewClient(options ...ClientOption) (*Client, error)
func NewServer(options ...ServerOption) (*Server, error)
```

Constructors apply all supplied Functional Options, validate the effective configuration and retain an immutable snapshot. They do not dial, listen, open sockets or start goroutines.

A Client requires both `WithClientAddress` and `WithClientSystemID`. A Server requires `WithServerListenAddress` or `WithServerListener` (not both). `WithClientDialer` and `WithServerListener` plug in TLS or other transports; see [CONFIGURATION.md](CONFIGURATION.md#tls-and-custom-transports).

## Client

```go
func (c *Client) Connect(ctx context.Context) error
func (c *Client) CurrentSession() (*Session, bool)
func (c *Client) Stop(ctx context.Context) error
```

- `Connect` performs TCP Dial followed by the neta-go Bind handshake and returns only after the Client is Bound or the attempt fails. Cancellation of the supplied Context after successful return does not close the Session.
- `CurrentSession` returns only the active Bound generation. It returns `(nil, false)` while disconnected, connecting, unbinding or stopped.
- `Stop` is terminal and idempotent. It cancels Connect/reconnect, gracefully Unbinds the current Bound Session and waits for internal teardown. It does not join arbitrary user callbacks.
- Automatic reconnect is disabled by default. When enabled, the Client uses the approved bounded Full-Jitter policy and never replays or resends an accepted Request.
- `WithClientOnRequestHandler(handler)` enables delivery of peer-originated Stream Requests to a bidirectional Client Session. Respond with `session.SendResponse(request.Sequence, payload, status)` using the supplied sequence. The handler uses the same bounded Application callback lane and ownership rules as the Server handler. A nil handler preserves the previous ignore/drain behavior. Combining a non-nil handler with `BindTypeUniDirectional` is rejected as invalid configuration.
- Requests and Responses may flow in both directions concurrently over a bidirectional Session; each side tracks its own outgoing Request sequences. A successful `SendRequest` or `SendResponse` admission is **not** a remote business acknowledgement.

## Server

```go
func (s *Server) Start() error
func (s *Server) Addr() net.Addr
func (s *Server) Stop(ctx context.Context) error
func (s *Server) AcceptDone() <-chan struct{}
func (s *Server) AcceptErr() error

func (s *Server) SendRequest(systemID string, payload []byte, completion CompletionHandler) (uint32, error)
func (s *Server) SendRequestOwned(systemID string, payload []byte, completion CompletionHandler) (uint32, error)
func (s *Server) SendNoWait(systemID string, payload []byte) (uint32, error)
func (s *Server) SendNoWaitOwned(systemID string, payload []byte) (uint32, error)
func (s *Server) Request(ctx context.Context, systemID string, payload []byte) (Response, error)
func (s *Server) SendResponse(req Request, payload []byte, status uint8) error

func (s *Server) Connection(systemID string) (ConnectionInfo, bool)
func (s *Server) Connections() []ConnectionInfo
func (s *Server) ConnectionDiagnostics(systemID string) (SessionDiagnostics, bool)
func (s *Server) CloseConnection(systemID string) error
func (s *Server) UnbindConnection(ctx context.Context, systemID string) error
```

The Server API has no `Session` type. Every connection is addressed by the SystemID the Client
sent in its Bind; a Server never has two Bound connections with the same SystemID.

- The send methods behave like the matching Client methods on that connection. They return
  `ErrUnknownConnection` when no Bound connection has that SystemID.
- `SendResponse(req, …)` answers an inbound Request on **the connection that delivered it**. The
  Request remembers its connection, so a late reply can never reach a newer connection that
  reconnected with the same SystemID (sequence numbers restart on every connection). If that
  connection is gone, the call returns its close cause; a Request not received by this Server
  returns `ErrForeignRequest`.
- `ConnectionInfo` is a read-only snapshot: `SystemID`, `RemoteAddr`, `State`, `ProtocolVersion`
  and `Stats`.

- `Start` opens the configured TCP listener and returns after the Accept loop is ready. A Server is terminal after Stop and cannot be restarted.
- `Addr` returns the actual bound address after Start, including the selected port when listening on port zero.
- `Stop` is terminal and idempotent. It closes the listener, closes Pre-Bind Sessions, gracefully Unbinds Bound Sessions and forces remaining Sessions if the caller Context expires. It waits for internal teardown, not user callbacks.

`WithBindValidator` is optional. If omitted, otherwise valid Binds with unique System IDs are accepted. Duplicate System IDs are rejected; an existing Session is never evicted to admit a duplicate.

`AcceptDone()` closes after the listener's Accept loop exits. `AcceptErr()` reports its terminal listener failure, if any, after `AcceptDone()`; a normal Stop leaves it nil.

## Session (Client side)

On the Client, `client.CurrentSession()` returns the active `*Session`; Client callbacks also receive it. The Server API never exposes it.

```go
func (s *Session) SendRequest(payload []byte, completion CompletionHandler) (uint32, error)
func (s *Session) SendNoWait(payload []byte) (uint32, error)
func (s *Session) SendResponse(sequence uint32, payload []byte, status uint8) error
func (s *Session) Unbind(ctx context.Context) error
func (s *Session) Close()
func (s *Session) Done() <-chan struct{}
func (s *Session) Err() error
func (s *Session) State() SessionState
func (s *Session) ProtocolVersion() ProtocolVersion
func (s *Session) SystemID() string
func (s *Session) RemoteAddr() net.Addr
func (s *Session) Diagnostics() SessionDiagnostics
```

### Sending

- `SendRequest` snapshots the supplied payload and attempts nonblocking local admission. On success it returns the assigned nonzero Sequence. The Completion callback receives the matching Response or terminal error.
- `SendNoWait` admits a one-way Stream Request without pending Response state or a Completion callback. Its successful return is local admission only.
- `SendResponse` sends a Stream Response using the original inbound Request Sequence. The payload is snapshotted before successful return.
- `SendRequest` requires a non-nil CompletionHandler. A successful admission does not mean the peer received or processed the Request.

### Closing and observation

- `Unbind` performs Graceful Unbind: it closes new Application admission, drains already admitted Application Frames in FIFO order and waits for the matching Unbind Response or a bounded close.
- `Close` initiates immediate Forced Close and returns without waiting for teardown.
- `Done` closes after transport loops, timers and internal Session state have been torn down and the terminal cause is immutable. It is not a user-callback join.
- `Err` returns the terminal cause and is immutable after Done. A clean graceful Unbind may have a nil cause.
- `State`, `ProtocolVersion`, `SystemID` and `RemoteAddr` expose Session state, selected wire version and peer identity/address.
- `Diagnostics()` returns a typed `SessionDiagnostics` snapshot: `CallbackPanicDiagnostics` contains `First`, `Recent`, `OnClose`, `Dropped` and safe rendered `PanicRecord` values. It does not expose raw recovered graphs. The Recent text budget does not bound all heap memory.

## Observability

- `Session.Stats()` returns `SessionStats`: state, pending Requests and the inbound/outbound
  Application queue depth (frames and bytes), read consistently under the Session lock.
- `Client.Stats()` / `Server.Stats()` return the owner-wide resource usage (outstanding
  Request credits, retained bytes, queued Application bytes/frames on a Server) and one
  `WorkerPoolStats` per callback pool. `ServerStats` also counts Bound and pre-Bind Sessions.
- Session, Client and Server stats expose `InboundFrameLimitRefusals` (including
  default closes), `BusyResponsesSent` (successful local batch write),
  `BusyResponsesDropped` (drained but no confirmed write, including a full allowance,
  shutdown or write failure), and `BusyResponsesReceived` (matched completions).
  Client and Server totals survive session teardown. These are transport events,
  not delivery receipts. The refusal count can include incomplete bodies.
- `WithClientLogger` / `WithServerLogger` accept an optional `neta.Logger`: any value with
  `Debug`, `Info`, `Warn` and `Error(msg string, args ...any)` methods (alternating key/value
  args). `*slog.Logger` satisfies it directly; other libraries (zap, zerolog, fluxlog, ...) plug
  in through a small adapter — see [examples/custom-logger](../examples/custom-logger). When set,
  the library logs connect/reconnect failures, Accept retries and failures, Bound, close cause
  and recovered callback panics. The default is nil (a nil pointer counts as nil): nothing is
  logged. The logger runs on library goroutines, possibly concurrently, and must not block.
  Every Server "session closed" record is emitted before `Server.Stop` returns, so the logger
  may be closed right after Stop.
- `Session.Diagnostics()` keeps the detailed callback panic history.

Stats are snapshots for dashboards and debugging; they take short internal locks, so poll them
at human time scales (for example once per second), not per message.

## Public data and callback types

- `BindType`: `BindTypeUniDirectional` or `BindTypeBiDirectional`. A uni-directional Client is requester-only: it sends Stream Requests, ignores incoming peer Requests and rejects `SendResponse` with `ErrProtocol`.
- `Request`: inbound Sequence and owned Payload delivered to a Server or bidirectional Client OnRequest handler.
- `Response`: matching Sequence, raw Status and owned Payload delivered to a Completion handler.
- `BindInfo`: peer SystemID, raw BindType and RemoteAddr supplied to BindValidator.
- `CompletionHandler`: `func(Response, error)`.
- Client callbacks: `OnBoundHandler` `func(*Session)`, `OnRequestHandler` `func(*Session, Request)`,
  `OnCloseHandler` `func(*Session, error)`.
- Server callbacks: `ServerBoundHandler` `func(systemID string)`, `ServerRequestHandler`
  `func(systemID string, req Request)`, `ServerCloseHandler`
  `func(systemID string, cause error, diagnostics SessionDiagnostics)` — the close handler gets the
  connection's final diagnostics because the connection can no longer be looked up.
- OnClose (both sides): the feature's pre-admission OnClose credit is reserved for eligible Sessions; callbacks start after `Done`, but `Done` and owner Stop do not join arbitrary user callbacks.
- `BindValidator`: `func(BindInfo) error`.

See [Configuration](CONFIGURATION.md) for every Functional Option and its default/range, and [Lifecycle](LIFECYCLE.md) for callback, ownership, timeout and shutdown semantics.

### Pinning a Server push to a connection

After validating a request (for example an application HELLO), retain
`ref := req.Connection()` rather than the payload. Compare subsequent requests'
references for equality. `ref.SendRequest(payload, completion)` and `ref.Close()`
can never affect a replacement connection with the same SystemID. `ref.Bound()`
is a snapshot; always handle the send error. Release references on disconnect.
Use `server.SendResponse(req, payload, status)` for a reply. SystemID sends
are for work that intentionally targets the current connection.
