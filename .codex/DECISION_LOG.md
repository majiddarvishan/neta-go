# Decision Log — neta-go / Pinex Compatibility

## Q-001 — Bind validation compatible with Pinex (2026-11-16)

**Status:** APPROVED — Option A  
**Approved by:** Project owner  
**Applies to:** GO-PINEX-002, GO-PINEX-005, GO-PINEX-008, GO-PINEX-012  
**Implementation:** NOT AUTHORIZED

### Decision

- Preserve the Pinex C++ 1.5.0 Bind wire format unchanged: `bind_type` (one byte) followed by the null-terminated `system_id`. No credential, password, token, extra header or new field is introduced.
- Design the Go Server with a **Bind Validator callback**. It receives at least the peer's `system_id` and the **actual transport remote address**; `bind_type` can be included to support validation policy. The callback determines whether to accept or reject the Bind.
- For accepted binds, return the normal Pinex-compatible `bind_resp` with status `rok = 0x00`; for rejected binds, use `rfail = 0xFF` in the existing header and follow the Pinex close/unbind lifecycle.
- A duplicate bound `system_id` must be rejected without removing or replacing the currently active session.
- Go Client should interoperate with Pinex C++ Server without added authentication fields.

### Explicit boundary

Checking a `system_id` and remote IP/address is **admission/authorization policy**, not cryptographic authentication or proof of peer identity. This mechanism does not prevent source-address spoofing across every threat model, shared-NAT identity confusion, network interception, or a hostile peer within the trusted network. Strong authentication would require a separate mechanism or compatibility-impacting protocol change and is **not part of this decision**. Transport and network policy remain deployment responsibilities.

### Follow-up resolution

Q-005 was resolved by the project owner on 2026-11-16: **Option B**, accepting a valid Bind when no custom Bind Validator is configured. See the Q-005 decision below.

### References

- [Port tasks](archive/design-2026-11/PINEX_GO_PORT_TASKS_2026-11-16.md)
- [Wire protocol contract](archive/design-2026-11/PINEX_WIRE_PROTOCOL_2026-11-16.md)
- [Project handoff](HANDOFF.md)

---

## Q-005 — Default Bind Validator policy (2026-11-16)

**Status:** APPROVED — Option B (Pinex-compatible permissive default)  
**Approved by:** Project owner  
**Depends on:** Q-001 — Bind validation Option A  
**Applies to:** GO-PINEX-002, GO-PINEX-005, GO-PINEX-008, GO-PINEX-012  
**Implementation:** NOT AUTHORIZED

### Decision

- If the Go Server is constructed **without a Bind Validator callback**, it will accept otherwise-valid Bind requests by default, matching the C++ Pinex behavior.
- This permissive default does **not** waive protocol validation, session-state checks, existing connection limits, or the duplicate-`system_id` check.
- If a Bind Validator callback **is configured**, its accept/reject decision is enforced. It may inspect at least the `system_id` and the actual TCP peer address; `bind_type` can also be provided.
- Duplicate `system_id` Bind attempts are rejected regardless of whether the validator is absent or present, without evicting the previously bound connection.
- Successful Bind uses the existing `bind_resp` with `rok=0x00`; rejection uses `rfail=0xFF`. Do not change the wire format.
- The public Go API must make the optional validator behavior explicit in documentation and examples.

### Security boundary

The no-validator default is permissive admission, **not** cryptographic authentication or a security boundary. It must not be represented as verified identity. Operators who need restricted admission should configure a validator and appropriate network controls; the protocol itself remains unchanged to preserve C++ Pinex compatibility.

### Acceptance criteria (planned, not implemented)

1. No validator + otherwise valid, nonduplicate Bind => accepted.
2. No validator + duplicate `system_id` => rejected; existing bound session stays registered.
3. Configured validator returning reject => rejected.
4. Configured validator returning allow + nonduplicate, valid Bind => accepted.
5. Protocol-invalid or disallowed-state Bind => rejected/closed per the Pinex protocol contract, independent of validator presence.
6. All four cases must be exercised against the matching C++ Pinex baseline, without adding custom fields to Bind frames.

Q-005 is **CLOSED**. No implementation, tests, or build commands were run as part of this decision.

---

## Q-002 — Idle-only Enquire Link (2026-11-16)

**Status:** APPROVED — configurable idle interval, `0` disables automatic sending  
**Approved by:** Project owner  
**Applies to:** GO-PINEX-002, GO-PINEX-006, GO-PINEX-011, GO-PINEX-012, GO-PINEX-013  
**Implementation:** NOT AUTHORIZED

### Owner requirement

"Enquire Link همیشه استفاده نمی شه. فقط وقتی که بسته ای رد و بدل نمی شه، ارسال می شه. قابل پیکربندی باشه. اگر 0 بود، ارسال نمی کنیم."

### Decision

- Expose a configurable **Enquire Link idle interval** on Go Client and Go Server connections. A positive interval enables idle-only automatic Enquire Link; **`0` disables automatic sending**.
- An Enquire Link Request may be sent only after no TCP protocol frame has been successfully exchanged **in either direction** on that bound session for the configured idle interval. This is inactivity detection, **not** a fixed-rate periodic ticker that sends pings while normal traffic is flowing.
- Any successfully received or sent Pinex frame constitutes session traffic and resets the inactivity measurement. The measurement is per connection/session and begins after successful Bind. Local pending work that has not been written on the wire is not proof of traffic.
- A new Enquire Link Request must not be initiated while another locally initiated Enquire Link is pending on the same session.
- Receiving an Enquire Link Request must still trigger the compatible Enquire Link Response with the same sequence number, **even when automatic sending is disabled (`0`)**.
- Preserve the Pinex 1.5.0 PDU encoding: `enquire_link_req=0x04`, `enquire_link_resp=0x84`, header-only frames and unchanged sequence correlation. This is a configurable Go-side keepalive policy, **not a wire format change**.
- Both client and server require tests with active traffic, inactive traffic, zero interval, a pending probe, and cross-language peers.

### Not specified by this approval

- The owner has not selected a numeric positive default interval. Document the exact configuration default at the public API/configuration design step; do **not** silently assert a default of `0` or any positive duration as part of this decision.
- The unanswered-probe response deadline, failure threshold and resulting session close behavior require a separate reviewed specification under GO-PINEX-011. Do not invent them while implementing.
- TCP keepalive is independent of this application-layer probe.

### Planned acceptance tests (not yet run)

1. Positive interval, ordinary inbound/outbound traffic at intervals shorter than the threshold => no automatic Enquire Link Request.
2. Positive interval, no traffic in either direction for the threshold => an Enquire Link Request is sent.
3. Any real incoming/outgoing Pinex frame before expiry => timer is rearmed from actual activity; it cannot send prematurely.
4. Interval `0` => no automatic Enquire Link Request, regardless of how long the session stays idle.
5. Interval `0` and peer sends Enquire Link Request => matching Enquire Link Response is still sent.
6. Locally initiated Enquire Link pending => do not send a second outstanding probe.
7. Go Client ↔ C++ Pinex Server and C++ Pinex Client ↔ Go Server => valid control PDU exchange.

Q-002 is **CLOSED** at the policy level. No code, tests or build actions were authorized or performed.

---

## Q-003 — Concurrency Safety and Callback Ordering (2026-11-16)

**Status:** HISTORICAL APPROVAL, **CALLBACK SERIALIZATION SUPERSEDED** by Q-003-R1 (2026-11-16); goroutine-safety, Session isolation, frame-safe sends and controlled shutdown remain binding  
**Applies to:** GO-PINEX-002, GO-PINEX-004, GO-PINEX-007, GO-PINEX-008, GO-PINEX-009, GO-PINEX-010, GO-PINEX-013  
**Implementation:** NOT AUTHORIZED

### Confirmed contract

1. **Goroutine-safe public APIs:** Go Client, Server and Session methods must support concurrent calls from multiple goroutines.
2. **Per-session callback ordering — SUPERSEDED by Q-003-R1:** Original rule required serial execution in receipt order; the owner subsequently replaced it with bounded, **configurable parallel application callback execution**. At a configured concurrency of 1, application callbacks are serial. See Q-003-R1 below; do not implement the original unconditional serial rule.
3. **Session independence:** A slow or blocked callback for one Session must not stall callbacks or network handling for unrelated Sessions. The owner approved independence, not unlimited background goroutines.
4. **Concurrent sends:** Multiple goroutines may send over a single Session concurrently; outgoing Frame bytes must not interleave or corrupt. A session-local serialized writer must preserve the integrity of each frame.
5. **Controlled shutdown:** On disconnect or shutdown, callback completion/cancellation and outstanding operations must be handled deterministically without duplicate terminal notifications, goroutine leaks, hangs or corrupted state.

### Engineering constraints for later API design

- The precise callback signatures, queue capacities, backpressure strategy, shutdown deadline and pending-request error taxonomy remain to be designed within GO-PINEX-002/004/007/010 and must not be silently assumed from this policy.
- Keep blocking user callback execution off unrelated Session readers/writers. Do not hold global/session transport locks across user callbacks.
- Race tests, concurrent-send frame-integrity tests, per-session order tests, cross-session isolation tests, and shutdown/churn tests are part of the planned acceptance work.
- These are requirements to implement later; **no application code is approved**.

Q-003 is **CLOSED as REVISED by Q-003-R1**; the original callback-serialization clause above is not current.

---

## NAM-001 — Go library naming (2026-11-16)

**Status:** CLOSED — APPROVED: `neta-go`  
**Approved by:** Project owner  
**Implementation:** NOT AUTHORIZED; the repository was subsequently renamed by the owner

### Final owner decision

- The selected name for the **native Go TCP Messaging Client/Server** is **`neta-go`** (NETA Go).
- The name **NETA** had been proposed as a short form of *Network Easy Transport API*; the owner explicitly selected the name `neta-go` (not a separately approved expansion).
- It must remain interoperable with the C++ Pinex 1.5.0 wire protocol. Choosing a Go library name does not rename or change C++ Pinex.
- NAM-001 originally settled the **library branding** only. The owner subsequently renamed the GitHub repository to `neta-go`; the proposed code package name `neta` and Go module path remain unapproved/undetermined.
- The current, owner-renamed GitHub repository is `majiddarvishan/neta-go` on branch `main` (verified 2026-11-16); the prior repository name was `majiddarvishan/go-simple-net`.
- The owner's GitHub repository rename does not authorize changes to code, module paths, imports, README branding outside documentation, further repository settings, or C++ Pinex naming.
- Naming collision, module-path availability, and trademark review have not been performed; verify as needed before public release.

### Next planning work

Continue Q-004 and the outstanding configuration/API details. No application implementation is authorized.

---

## Q-004 — Optional features scope for neta-go V1 (2026-11-16)

**Status:** CLOSED — APPROVED OPTION A (lean V1 Core), 2026-11-16  
**Applies to:** GO-PINEX-002, GO-PINEX-008, GO-PINEX-009, GO-PINEX-010, GO-PINEX-011, GO-PINEX-014  
**Implementation:** NOT AUTHORIZED

### Background from the existing project task plan

The uploaded Go sample includes several application-oriented features that are not part of Pinex C++ 1.5.0's wire contract. Go V1 must remain a general-purpose, interoperable TCP messaging library rather than inherit SS7-specific or sample-only policy.

### Approved V1 Core (retain)

- Shared Pinex-compatible codec, TCP client/server, session and Bind/Unbind state machine.
- Opaque binary payload, stream request/response, sequence correlation and request deadlines.
- Concurrent-safe public API, per-session ordered callbacks, frame-safe concurrent writes and independent sessions per approved Q-003.
- Bounded queues, backpressure and connection admission for predictable resource behavior; FIFO by default.
- Configurable client reconnect, transport timeouts, TCP keepalive and approved idle-only Enquire Link (Q-002), including `0` to disable automatic sending.
- Controlled closure, terminal event notifications, and direct Go↔C++ Pinex interop tests.

### Approved V1 exclusions / future backlog

| Feature | Proposal | Rationale |
|---|---|---|
| Generic Circuit Breaker | Defer to a later optional component | Application policy and failure thresholds should not obscure TCP/session behavior |
| Business/application Rate Limiter | Defer to caller or middleware | Do not conflate with required transport backpressure and resource limits |
| Sequence-based message Deduplicator | Exclude from Core, no implicit dedup | Pinex sequence is for correlation, not a global deduplication identity |
| Priority Queue | Defer; use bounded FIFO in Core | Preserve simple, deterministic traffic flow and control frames' ability to progress |
| Prometheus metrics exporter/dependency | Defer; consider minimal neutral hooks in Go API design | Avoid coupling networking Core to a metrics backend |
| Protobuf/SS7 business handlers | Out of scope | Payload must remain opaque; application owns serialization |
| Multi-client load-balancing Group | Separate future task | Not required for the initial client/server compatibility milestone |

**Important distinction:** Transport-level queue bounds, per-session admission and backpressure **remain mandatory in Core** even though business Rate Limiter and Circuit Breaker are proposed for deferral. Control PDUs must not starve behind regular payload backlog.

### Approved acceptance checks (to verify during implementation)

- V1 can perform complete Bind, Stream, Enquire Link and Unbind interoperability against C++ Pinex with only the Go Core.
- No optional application feature is needed to get a usable client/server.
- No automatic sequence deduplication; repeated valid sequence-like payload content is not dropped.
- Overloaded sessions use defined bounded behavior and do not cause unbounded memory growth.
- Optional application policies can be layered outside the public API without wire changes.

### Approval resolution

The owner explicitly selected **Option A** on 2026-11-16. The lean V1 scope above is **approved** and Q-004 is **CLOSED**.

The approval does **not** authorize code implementation, module/repository renaming, tests, deployments, or changes in the C++ Pinex repository. Detailed API signatures and numerical limits remain open for design.

---

## Design handoff after Q-004 approval (2026-11-16)

The next **design draft** has been recorded in [NETA_GO_PUBLIC_API_CONFIG_DESIGN_2026-11-16.md](archive/design-2026-11/NETA_GO_PUBLIC_API_CONFIG_DESIGN_2026-11-16.md). It distinguishes approved owner contracts from suggested (unapproved) exported API structure, numerical defaults, queue capacity and missing Enquire Link response behavior.

**Resolved after this handoff:** Q-006 default idle interval **30s** (Option B, approved) and Q-007 response timeout **10s**, close on missing matching reply, reconnect only when enabled (approved). **Resolved:** Q-008 Option A (4 MiB per-session outgoing FIFO and fail-fast) is now approved. **Resolved:** Q-009 Option B (close only the saturated Session on incoming callback queue overflow). **Still open:** Q-010 (inbound/global/session capacity defaults and control reserve), API-001..004 (exact Go API and configuration semantics). No code work is authorized.

---

## Q-006 — Default Enquire Link idle interval (2026-11-16)

**Status:** CLOSED — APPROVED OPTION B  
**Approved by:** Project owner  
**Applies to:** GO-PINEX-002, GO-PINEX-006, GO-PINEX-011, GO-PINEX-012  
**Implementation:** NOT AUTHORIZED

### Decision

- The default value of `EnquireLinkIdleInterval` for **neta-go Client and Server** is **30 seconds**.
- This is an *inactivity threshold*, not a fixed-period heartbeat. Automatic Enquire Link is sent only if no valid Pinex frame has actually been exchanged in **either direction** on the bound session for 30 seconds, or for the configured positive interval.
- Each completed outgoing/incoming Pinex frame refreshes the per-session activity timestamp; the idle timer begins once Bind succeeds.
- Setting the interval explicitly to `0` disables **automatic sending**; responding to a peer's incoming Enquire Link remains mandatory.
- At most one locally initiated Enquire Link can be pending for a session. Requests and responses retain the Pinex 1.5.0 control PDU wire format and sequence behavior.
- The default differs from the current C++ Pinex implementation's lack of automatically initiated Enquire Link, but is **wire compatible** with that implementation.

### Unresolved, not part of Q-006

**Q-007** remains open: response deadline for an outstanding Enquire Link and whether to close the session if the matching reply is missing. No default deadline or failure action was approved by selecting Q-006 B.

### Future tests (not run)

- Default no-traffic session after Bind sends a probe on 30s idle, not on a 30s fixed ticker during active messaging.
- A recent inbound or outbound frame prevents a premature probe.
- Explicit zero disables automatic probes but responses to peer probes still work.
- One pending local probe does not generate another, and Go↔C++ Pinex control frames interoperate.

**No code, tests, module changes or repository renames are authorized by this decision.**

---

## Q-007 — Enquire Link response timeout and session failure policy (2026-11-16)

**Status:** CLOSED — APPROVED (10s configurable default; close on unanswered probe)  
**Approved by:** Project owner  
**Applies to:** GO-PINEX-002, GO-PINEX-006, GO-PINEX-007, GO-PINEX-009, GO-PINEX-011, GO-PINEX-012, GO-PINEX-013  
**Implementation:** NOT AUTHORIZED

### Decision

1. For neta-go Client and Server, the Enquire Link **response timeout** is independently configurable, with **10 seconds as the default**.
2. The deadline starts **after the complete Enquire Link Request has actually been written** to TCP, not when the frame is merely queued.
3. A valid reply must be an `enquire_link_resp` with the **exact sequence number** of the outstanding local Enquire Link Request. Other traffic, including normal `stream_req` and `stream_resp`, must **not** substitute for or clear this pending probe.
4. When the configured response deadline expires without a matching response, consider the Session unhealthy and **close it**. The terminal close notification must happen only once, and pending application operations must be completed/failed according to the Session close contract.
5. **Client reconnect** after this close is permitted **only if Auto Reconnect is configured/enabled**. Server does not initiate client-style reconnect.
6. Preserve the existing policy of **no more than one outstanding locally initiated Enquire Link per Session**.
7. An incoming peer-originated Enquire Link must still be answered, including with automatic Enquire Link disabled (`EnquireLinkIdleInterval=0`). A zero idle interval prevents initiating probes and thus there is no local probe to time out.
8. No new status, header field, opcode, token, or other wire change is authorized; the design remains compatible with C++ Pinex 1.5.0.

### Race and failure cases to test later

- Response arrives before deadline: clear only the matching probe; no close caused by that deadline.
- Only unrelated traffic arrives while probe is pending: probe still times out and session closes.
- Matching response arrives simultaneously with timeout: use a single atomic/serialized completion winner; no double close or double event.
- TCP write fails or socket closes before the full probe is written: transport close/error handling applies; do not start a phantom response deadline.
- Reconnect disabled: close terminally; reconnect enabled: obey the separately configured retry policy.
- Peer sends a request while waiting: always send compatible Enquire Link response regardless of local outbound probe state, subject to the bounded transport/close rules.

### Still open

- Q-008 (subsequently CLOSED / Option A): 4 MiB outgoing queue per Session, fail-fast on saturation. Remaining inbound/global admission details are tracked separately in Q-009.
- Detailed numerical/default/retry settings beyond Q-007, public API signatures and close/pending error taxonomy remain part of GO-PINEX-002/011 design. This decision did **not** authorize any code, tests or operational changes.

---

## Q-008 — Bounded outgoing queue and Fail-Fast (2026-11-16)

**Status:** CLOSED — APPROVED OPTION A  
**Approved by:** Project owner  
**Applies to:** GO-PINEX-002, GO-PINEX-004, GO-PINEX-007, GO-PINEX-008, GO-PINEX-009, GO-PINEX-010, GO-PINEX-012, GO-PINEX-013  
**Implementation:** NOT AUTHORIZED

### Approved requirements

1. `MaxQueuedOutgoingBytes`: **4 MiB (4 * 1024 * 1024 bytes)** by default, separately configurable **per Session**.
2. This queue is bounded FIFO for **Application Stream PDUs**, counted by their full serialized frame length, **including the 10-byte Pinex header**. It is an outgoing queue limit, **not** the server's total memory budget and **not** an increased maximum wire frame size.
3. On an application frame not fitting the remaining capacity, `SendRequest` or `SendResponse` must **fail immediately** with a distinct **Queue Full** error. No indefinite waiting for capacity, silent dropping, partial admission, or unexpected deferred sends.
4. A request rejected at admission must have **no orphaned pending sequence/response timer**, and no corresponding application PDU may be transmitted. Concurrent goroutines' admission/accounting must remain race-free under Q-003.
5. Preserve a **bounded, separately admissible control-PDU path/headroom** for Bind/Unbind and Enquire Link responses/requests as appropriate to the lifecycle, so a full Application FIFO does not silently starve protocol control. This does **not** permit unlimited control buffering, interleaved bytes, or reordering of already queued Application Stream PDUs.
6. Specifically retain Pinex-compatible Unbind ordering: a queued `unbind_resp` must be sent after earlier writes are drained when possible, with the established **10-second Unbind protocol deadline** protecting an undrainable connection.
7. No generic Circuit Breaker, application Rate Limiter, message Deduplicator or priority queue is introduced by Q-008.

### Explicit non-decisions

- The numeric **incoming callback queue** limit, incoming pause/overflow behavior, control headroom in bytes/count, global/server queued-memory budget, and bound-session capacity are **not** covered by the 4 MiB approval.
- Those belong to **Q-009** and must remain visibly open until specified/reviewed.
- Public API method signatures and whether additional send modes are supported remain under API-001.

### Planned acceptance tests (not run)

- Concurrent sends never exceed 4 MiB of admitted queued Application frame bytes per Session; byte accounting includes each full header.
- An over-capacity send returns Queue Full promptly, neither transmits nor leaves an outstanding Sequence entry, and a later send succeeds after capacity drains.
- Incoming Enquire Link/Unbind works while Application queue is full; control buffering stays bounded.
- The single-writer framing invariant and Pinex Unbind's required ordering/deadline hold even during backpressure and TCP stalls.
- A large number of sessions cannot grow unchecked because Q-009 must additionally define aggregate admission.

**Q-008 is CLOSED; implementation is still not authorized.**

---

## Q-009 / Q-010 — Follow-on resource design (2026-11-16)

**Status:** Q-009 CLOSED / APPROVED OPTION B; Q-010 subsequently CLOSED / APPROVED OPTION A with all defaults configurable (2026-11-16).  
**Reference:** [NETA_GO_RESOURCE_ADMISSION_DESIGN_2026-11-16.md](archive/design-2026-11/NETA_GO_RESOURCE_ADMISSION_DESIGN_2026-11-16.md)

- **Q-009 APPROVED B:** close the specific Session promptly on an incoming Application frame that cannot be admitted to its bounded callback backlog; no pause/resume recovery policy for queue overflow in V1. See the Q-009 decision below.
- **Q-010 APPROVED OPTION A (2026-11-16):** configurable initial defaults: inbound Callback queue 4 MiB per Session, server-wide queued Application bytes 256 MiB, max 1024 bound Sessions, 128 pre-bind connections with 30s handshake deadline and 4 KiB control reserve per Session. Approved global overload: outgoing => Queue Full without close; incoming => close offending Session; new Bind at bound limit => reject without eviction. The 256 MiB quota is not process RSS. See the specific Q-010 decision below.
- **API-004 OPEN:** choose a Go configuration representation distinguishing **omitted** `EnquireLinkIdleInterval` (approved default 30s) from explicitly provided `0` (disable). Ordinary zero-valued `time.Duration` alone cannot represent both states.

Numeric limits now approved: **outgoing 4 MiB/Session (Q-008)** plus **incoming 4 MiB/Session, aggregate 256 MiB/Server, 1024 bound Sessions, 128 pre-bind, pre-bind timeout 30s and control reserve 4 KiB/Session (Q-010)**. These are configurable defaults, not hardcoded constants or a full-process RSS cap. No implementation is authorized.

---

## Q-009 — Incoming callback queue overflow (2026-11-16)

**Status:** CLOSED — APPROVED OPTION B (close saturated Session)  
**Approved by:** Project owner  
**Applies to:** GO-PINEX-002, GO-PINEX-004, GO-PINEX-008, GO-PINEX-009, GO-PINEX-010, GO-PINEX-012, GO-PINEX-013  
**Implementation:** NOT AUTHORIZED

### Approved behavior

- Deliver Application Stream callbacks for each Session serially in receipt order (Q-003), using a **bounded** incoming callback backlog. The byte/count limit is separately configurable, with the numeric default pending under Q-010.
- If a valid incoming Application frame **cannot be admitted** without exceeding its Session's callback backlog capacity, **close that Session promptly** with a distinct resource-limit/overload cause. An exactly full queue is not by itself a failure until a new frame cannot fit.
- **Do not** silently drop or skip the overflow frame, accept it into unbounded memory, wait indefinitely for callback capacity, or switch to a pause/resume recovery mechanism under Q-009. The overflowing Session has a terminal transport close instead.
- The triggering Session must stop accepting new application work, release owned transport/buffer/timer/queue reservations and pending requests, and emit **no duplicate terminal notification**. Do not evict other Sessions, cancel their callbacks, or hold a global registry lock while invoking any user Callback.
- An explicitly configured Client Auto Reconnect policy may reconnect after closure, following its separate retry rules; a Server does not attempt to reconnect its accepted peers.
- Incoming Control PDUs already decoded **before** overflow remain governed by the existing protocol/state rules. Once the Session closes due to overflow, do not assume that a later control frame can be processed through a closed TCP connection. Preserve per-frame order and Pinex Wire compatibility.
- **Q-003 boundary:** a user callback currently blocked indefinitely cannot be forcibly killed by the Go library. Transport shutdown must not wait forever on such a callback; exact terminal-callback delivery and waiting semantics need a separate API/Lifecycle contract. Never promise guaranteed completion of arbitrary user callback code.

### Separate, not approved by this decision

- **Q-010 (subsequently CLOSED / APPROVED OPTION A):** default inbound queue capacity, global/server queue budget, max bound Sessions, pre-bind limits and bounded control reserve. Exact callback completion/active-frame accounting details are still part of the API/runtime design.
- Whether the *same close-on-exhaustion* policy should apply to a global queue budget (as opposed to Session-local queue exhaustion) belongs to Q-010 and is **not** silently decided here.
- API error names, Session Close event ordering, and cancellation behavior remain under GO-PINEX-002/004 design.

### Planned tests (not run)

- A slow Session callback fills the incoming backlog: next non-fitting Application frame closes **only that Session**, returns/fires the specific overload cause once, and releases its buffer/timer/request registrations.
- Two other Sessions receiving traffic concurrently remain responsive and preserve callback order, even when the overloaded Session's callback is blocked.
- No hidden message drop, no pause/resume recovery on overflow, no double terminal callback.
- Boundary accounting at exactly-full versus one additional non-fitting frame; fragmentation, disconnect and callback completion races; client reconnect if explicitly enabled.

Q-009 is **CLOSED**, and no code, tests, deployments or module/repository renames are authorized.

---

## Q-010 — Configurable resource defaults and global overload (2026-11-16)

**Status:** CLOSED — APPROVED OPTION A WITH EXPLICIT CONFIGURABILITY  
**Approved by:** Project owner  
**Applies to:** GO-PINEX-002, GO-PINEX-004, GO-PINEX-005, GO-PINEX-008, GO-PINEX-009, GO-PINEX-010, GO-PINEX-012, GO-PINEX-013  
**Implementation:** NOT AUTHORIZED

### Approved defaults (ALL configurable)

| Setting | Default | Scope |
|---|---:|---|
| `MaxQueuedIncomingBytes` | **4 MiB = 4,194,304 bytes** | Waiting Application callback Frames, per Session |
| `MaxAggregateQueuedFrameBytes` | **256 MiB = 268,435,456 bytes** | Aggregate admitted queued Application Frames, per Server |
| `MaxBoundSessions` | **1024** | Bound Sessions, per Server |
| `MaxPendingPreBindSessions` | **128** | Pending pre-bind TCP connections, per listener |
| `PreBindHandshakeTimeout` | **30 seconds** | Absolute deadline from TCP acceptance |
| `MaxQueuedControlBytes` | **4 KiB = 4,096 bytes** | Bounded Control PDU allowance, per Session |

- **All six parameters must be independently configurable** in the public Go Client/Server/Session configuration as applicable. They are **defaults**, not immutable values. Validation and representation of omitted vs explicit configuration are API-design work, not permission to hardcode policy.
- The **outgoing Application FIFO** separately retains its **configurable 4 MiB default per Session** from Q-008. The incoming limit and outgoing limit are **distinct**, even though both have a 4 MiB default.
- No eager per-Session allocation of the full configured capacity. Use dynamic, accounted, bounded allocations.
- The 256 MiB aggregate value caps queued Application frame bytes for one Server, **not process RSS, network kernel buffers, goroutine stacks or all application-owned memory**. Pre-bind buffers, active callbacks, in-progress frames and Control PDUs need separate bounded accounting in the subsequent API/implementation contract.

### Approved overload outcomes

1. **Outgoing new Application Frame:** if its Session-local or Server-wide aggregate limit would be exceeded, return a prompt **Queue Full** error; **keep the Session connected**. Do not enqueue or transmit a partial Frame or leave orphan Pending Request state.
2. **Incoming new Application Frame:** if admission would exceed either its Session-local incoming callback queue or the Server-wide aggregate queued-frame budget, **close only that originating Session**, with a distinct overload cause. Do not evict healthy unrelated Sessions, silently discard the frame or turn this into pause/resume handling.
3. **New Bind at bound-Session limit:** reject that new Bind with the existing Pinex-compatible status (`rfail`) where protocol state/available resources permit; do not evict existing bound peers or replace existing System IDs.
4. **Too many pre-bind connections:** refuse excess sockets before allocating a full Session. Absolute **30s** pre-bind deadline remains enforced even with partial frames.
5. **Control queue exhausted:** its distinct **4 KiB per-Session** allowance remains bounded. If required Control PDU progress cannot be achieved within limits, close **that** Session in a controlled way instead of permitting unbounded memory growth. Do not interleave frame bytes, reorder already queued Application frames, or override the Pinex-compatible Unbind drain/10s deadline.

### Important integration and follow-up

- All above behaviors must preserve Q-003 callback isolation, Q-007 Enquire Link response handling, Q-008 outgoing Fail-Fast and Q-009 incoming close-on-overflow. No change to the C++ Pinex wire protocol.
- **API-004 remains OPEN:** the Go Config must distinguish *omitted* `EnquireLinkIdleInterval` (default 30s) from an explicitly configured `0` (disable automatic probes); similarly distinguish omitted limits from invalid explicit zero where required. Propose a concrete config representation and validation before code.
- **API-001/002:** determine exact Session Callback ordering on forced Close, byte accounting for currently executing/in-progress frames, source of global budget ownership and cancellation/pending completion semantics.
- A configured maximum is an admission policy, not pre-allocated memory and not a guarantee about total resident memory. Deployment-specific sizing may override all defaults.

### Future acceptance tests (planned, NOT run)

- For every configuration key: omission selects documented default; explicit valid override is honored; invalid settings fail deterministically.
- Test exactly-at-limit vs one-frame-over for inbound/global/control budgets and bound/prebind admission; simultaneous goroutines must not over-admit.
- Failed outgoing admission leaves Session open and request-tracking clean; failed incoming/global admission closes only offender.
- Pre-bind flood and duplicate ID behavior preserve existing Sessions; Control/Unbind remain bounded and wire-compatible.
- No eager full-capacity allocations, no duplicate Close event, and no unbounded goroutine/buffer retention.

**Q-010 is CLOSED. No code, tests, deployment or repository/module rename is authorized.**

---

## API-004 — Go configuration representation (2026-11-16)

**Status:** CLOSED — OWNER APPROVED OPTION A (Functional Options), 2026-11-16  
**Detailed draft:** [NETA_GO_API_004_CONFIGURATION_CONTRACT_2026-11-16.md](archive/design-2026-11/NETA_GO_API_004_CONFIGURATION_CONTRACT_2026-11-16.md)  
**Implementation:** NOT AUTHORIZED

Q-010 requires all resource ceilings, pre-bind deadline and Control reserve to be independently configurable, and Q-002/Q-006 require omitted `EnquireLinkIdleInterval` to use 30s while an **explicit** `0` disables outgoing Enquire Link.

- **APPROVED Option A:** Go-native typed Functional Options applied over complete defaults, validated as a whole into immutable effective per-instance config. Omitted means default; explicit override (including idle interval zero) remains distinguishable. Invalid resource zero/negative is rejected, not interpreted as unbounded.
- **Option B not selected:** public Config structs using optional/pointer fields as the primary API. Internal/private structs and resolved configuration snapshots are still allowed.
- No live hot-reload semantics are approved; no released exported identifier, package/module path or source changes have been chosen.

**Owner approved Option A:** API-004 is **CLOSED**. Client/Server use typed Functional Options with internally applied complete defaults, independent explicit overrides, validation before starting Dial/Listen, and immutable effective per-instance settings. Caller omission of `EnquireLinkIdleInterval` means 30s; explicit `0` disables outgoing auto-probes, while inbound requests are still answered. No hot reload requirement. Exact exported option/constructor names remain under API-001. See [API-004 contract](archive/design-2026-11/NETA_GO_API_004_CONFIGURATION_CONTRACT_2026-11-16.md). API-001, API-002 and API-003 remain OPEN. No code or tests authorized.

---

## API-001 — Public Client/Server/Session design follow-up (2026-11-16)

**Status:** DRAFT / OWNER CHOICE OPEN — no API-001 completion model approved  
**Design:** [NETA_GO_PUBLIC_API_001_DESIGN_2026-11-16.md](archive/design-2026-11/NETA_GO_PUBLIC_API_001_DESIGN_2026-11-16.md)

- Approved API-004 functional options shape is carried into the Client/Server construction and configuration plan.
- Proposed public concepts: Client, Server, Session, Session-bound incoming Request and explicit Response with original Sequence and header Status, per-Session ordered callbacks, and predictable Close/Done behavior under Q-003/Q-008/Q-009.
- **API-001a CLOSED / owner approved A (2026-11-16):** nonblocking request submission with callback completion is V1's primary interface; synchronous Context-first Request (B) was not selected. Pinex 1.5.0 wire compatibility and raw binary payload remain mandatory.
- Do not confuse successful enqueue with network delivery or remote application processing. Completion and transport shutdown guarantees need separate, testable contracts, particularly when arbitrary user callbacks never return.
- Exact method/handler names, Go package/module path, error taxonomy, byte ownership (PERF-002), callback completion bounds (PERF-003), timer/reconnect details remain OPEN. **Performance is a first-class V1 requirement**: evaluate measured allocations/op, copy counts, p95/p99 latency, throughput, GC and concurrency scaling; no numeric performance SLA has yet been approved. No source changes are authorized.

---

## API-001a and PERF-001 — Asynchronous Request model and performance priority (2026-11-16)

**API-001a Status:** CLOSED — OWNER APPROVED OPTION A  
**Performance priority:** OWNER REQUIREMENT — performance is **very important**, first-class V1 engineering criterion  
**Implementation:** NOT AUTHORIZED

- Go Client/Server/Session API must expose a **nonblocking/callback-first primary Request path**. Local SendRequest-style admission returns promptly, with accepted local sequence or a typed failure (such as Q-008 Queue Full); it does **not** wait for the peer's response, nor imply network delivery or application processing.
- Every admitted pending Request completes through **one** local completion path (matching response, timeout, transport failure, shutdown), without double completion or leaked tracker; exactly how the callback is registered is still API-001b.
- Option B (primary synchronous `Request(ctx,...)` returning the peer's response) is **not selected** for V1. Any future optional blocking helper requires separate design and must not degrade the async hot path.
- Performance affects **V1 readiness**: benchmark throughput, response latency percentiles, per-frame allocations/copies, GC pressure, memory and contended multi-Session scaling; protect existing wire and correctness contracts. Numerical pass/fail gates must be defined from reproducible measurement, and **no numeric target is approved**.
- Avoid unbounded goroutines, queues or per-Request completion registrations. Keep Q-003 callback ordering, Q-008/009/010 bounded admission, and Pinex wire semantics.
- **PERF-002 remains OPEN:** decide public `[]byte` ownership/lifetime, choosing between safe copying and explicitly bounded borrowed views (or a measured hybrid). Do not claim zero-copy from the async choice alone.
- **PERF-003 remains OPEN:** bounded outstanding Request/completion admission, dispatch and shutdown semantics under slow user callbacks.
- **Documents:** [Public API Design](archive/design-2026-11/NETA_GO_PUBLIC_API_001_DESIGN_2026-11-16.md) and [Performance Contract](archive/design-2026-11/NETA_GO_PERFORMANCE_CONTRACT_2026-11-16.md).

Owner approval is a **design decision only**. No source modification, benchmarks or execution is authorized.

---

## NAM-002 — Owner-renamed GitHub repository (2026-11-16)

**Status:** RECORDED / VERIFIED — repository path changed by owner, not by this assistant  
**Previous repository:** `majiddarvishan/go-simple-net`  
**Current canonical repository:** `majiddarvishan/neta-go`  
**SSH URL:** `git@github.com:majiddarvishan/neta-go.git`  
**Current branch:** `main`

GitHub connector reads confirm existing `.codex` files are present under the new repository path. The owner changed the GitHub repository name; the assistant only updated `.codex` references. At the root of `main`, neither `go.mod` nor `README.md` was found through the file lookup; this is **not** evidence of a Go module rename. **API-003 remains OPEN** for package and module-path decisions. Pinex C++ and source code remain outside the scope of this documentation update; no tests or builds have been run.

---

## PERF-002 — Payload Ownership / Copy Cost (2026-11-16)

**Status:** CLOSED — OWNER APPROVED OPTION A: Safe Snapshot + Owned Receive  
**Approval:** Project owner explicitly selected Option A after comparison with borrowed buffers and ownership transfer.  
**Implementation:** NOT AUTHORIZED

### Approved public ownership contract

1. **Outgoing `[]byte`:** For an accepted asynchronous `SendRequest`, `SendResponse`, or no-wait Stream send, the library captures the provided payload in **independent internal storage before successful return**. The outgoing frame carries exactly the bytes supplied during the call, independent of subsequent changes to the caller's slice. The library must not rely on the caller's backing array after returning success. The caller must not concurrently modify the source slice *while the snapshot is being made*; a Go slice cannot provide a consistent concurrent snapshot of racy writes.
2. **Admission and copy cost:** Validate frame and quota first where possible; failed local admission retains no caller payload, writes no frame and leaves no pending tracker. The intended normal hot path is **one library-level payload copy into the private outgoing frame** (10-byte Pinex header plus payload), with no extra internal copy between FIFO and the single writer. TCP/kernel copies can still occur: this is **not** end-to-end zero-copy.
3. **Incoming `[]byte`:** Decode into a separately owned buffer, **preferably reading the payload directly into its final owned destination** without an intermediate payload copy. Deliver that buffer to the user callback; the application **may retain it beyond callback return**. The library will not mutate, recycle or pool the user-visible backing buffer after handoff. The payload remains opaque and binary-safe; Sequence and header status are preserved for request/response handling.
4. **Memory and concurrency:** No aliasing of mutable internal scratch with callback-visible payload. While waiting for delivery, incoming payloads remain subject to approved Q-009/Q-010 queue admission rules, with additional bounded in-progress/active accounting to be designed under PERF-003/API-001b. Memory retained by the application after handoff is outside the library's queued-frame accounting and process-RSS guarantee.
5. **Pooling:** Optional internal-only buffer pooling is a subsequent **PERF-004 OPEN** optimization, allowed only after all library users finish with each buffer; no automatic reuse of user-visible incoming payload. No public Borrowed/Ownership Transfer API is approved for V1. No unsafe/zero-copy API is implied.

### Explicitly not decided by this approval

- Outstanding pending/completion count limits, Server aggregate completion slots, incoming callback event-count limit and their numeric defaults (**PERF-003 OPEN**).
- Whether an admitted request's completion callback must run after forced close, callback dispatch and `Done`/terminal notification ordering (**API-001b OPEN**).
- Timer policy, request timeout defaults, reconnect and public method names (**API-002/API-001 OPEN**).
- Concrete size-class pooling, runtime benchmarks or numeric performance SLA (**PERF-004/PERF-001 OPEN**).

**Detailed design:** [NETA_GO_PERF_002_003_API_001B_DESIGN_2026-11-16.md](archive/design-2026-11/NETA_GO_PERF_002_003_API_001B_DESIGN_2026-11-16.md).  
**Next:** PERF-003, then API-001b. No coding, tests, benchmarks or operational changes.

---

## PERF-003 — Bounded Pending / Completion Admission (2026-11-16)

**Status:** OWNER APPROVED OPTION A — **count-bounded model APPROVED**; numeric defaults and remaining lifecycle details OPEN  
**Approval:** Project owner explicitly selected Option A after comparison with reliance on existing byte queue limits (Option B).  
**Implementation:** NOT AUTHORIZED

### Approved model (policy level)

1. Asynchronous callback-based `SendRequest` uses **bounded outstanding Request/Completion count** rather than relying solely on outgoing byte queues. A request may have left the Writer's FIFO and still be pending a response or queued for delivery to a callback. Such work must remain accounted.
2. Apply **independently configurable per-Session and Server-aggregate count ceilings**. This includes Client-owned Sessions locally; the Server aggregate counts its own Sessions. Capacity is a lazy admission limit, not eager preallocation.
3. The count admission covers the **complete async lifecycle** of an accepted request: waiting for a peer response, a terminal result queued for callback delivery, and the actively executing completion callback (subject to forced-close semantics still open under API-001b). A response/timeout/close transition must not create additional unbounded completion work.
4. On reaching either count ceiling, **reject a new callback-based Request immediately**, without publishing a frame or retaining its pending/sequence state; **keep that Session connected**. The public error should be distinguishable from normal success and from Q-008's outgoing byte-based Queue Full; exact exported error spelling is still OPEN.
5. Preserve all **previously approved** Q-003 same-Session callback serialization and Session independence, Q-008 outgoing 4 MiB/Session byte cap and fail-fast behavior, Q-009 incoming overload closes only offender, and Q-010 aggregate queued-byte budget. These limits complement rather than replace one another.
6. Use the already-approved **API-004 typed Functional Options** to configure the new count ceilings independently; invalid zero/negative count limits should be rejected at configuration validation, not treated as unbounded. Avoid per-Request goroutine fan-out and unbounded callback queues in the design.

### Not approved by this selection

- The previously illustrated count values **1024 per Session** and **65536 per Server** were *examples only*. They are **NOT APPROVED defaults or SLAs**; final defaults, practical maxima and sizing methodology still require assessment/approval.
- A **separate incoming callback event-count cap**, although technically recommended to protect the number of small/empty events, was **not explicit in the owner's selected Option A wording**; the precise cap and overload policy extension remain a design proposal. Existing Q-009/Q-010 incoming **byte limits** and Session-only close reaction stay binding.
- Forced-close behavior, exact completion callback delivery/credits release for a stuck user callback, `OnClose` vs `Done` and terminal event order remain **API-001b OPEN**. Internal once-only settlement is not a promise of unconditional callback execution.
- Start of Request deadline (on admission vs completed TCP Write), defaults, Connect/Bind/Reconnect/Stop policy remain **API-002 OPEN**.
- Specific completion scheduler / timer implementation, any optional internal pooling, exported API names, numerical performance thresholds, builds/benchmarks/tests remain OPEN.

### Next design-only review

Finalize API-001b's forced-close/callback guarantees and then the remaining PERF-003 numerical/event-count details. Keep the contract and open questions reflected in [NETA_GO_PERF_002_003_API_001B_DESIGN_2026-11-16.md](archive/design-2026-11/NETA_GO_PERF_002_003_API_001B_DESIGN_2026-11-16.md), [Performance Contract](archive/design-2026-11/NETA_GO_PERFORMANCE_CONTRACT_2026-11-16.md) and [Handoff](HANDOFF.md).

**Option B (byte FIFO bounds only) is NOT SELECTED. No code, tests, benchmarks or operational changes are authorized.**

---

## Q-003-R1 — Configurable Parallel Application Callback Dispatch (2026-11-16)

**Status:** OWNER APPROVED — replaces the unconditional same-Session callback serialization clause in Q-003  
**Owner selection:** **Option B** — parallel application callbacks with configurable maximum concurrency; setting **1** reproduces the serial processing mode for application messages.  
**Implementation:** NOT AUTHORIZED.

### Binding revision

1. The original Q-003 **unconditional serial and non-overlapping application callback rule is revoked**. Deliver received Application messages via bounded Session-local dispatch, with a **positive independently configurable max number of concurrent application callbacks per Session**. Actual execution may overlap when the configured value is greater than one.
2. **Concurrency = 1:** only one application message handler at a time for that Session; subsequent application messages wait, as in old Q-003. **Concurrency > 1:** multiple application handlers for the same Session may run at once; **completion order is not guaranteed**. Preserve FIFO **queue admission/dispatch selection order**, not sequential completion, for parallel mode. Do not infer delivery-order completion.
3. The per-Session limit must be enforced without one unbounded goroutine per received message. Incoming waiting backlogs remain subject to **Q-009/Q-010** configurable byte bounds; if a valid Application frame cannot fit the bounded waiting queue, **close only that Session**, with no silent loss or backpressure policy change. A per-Session worker limit does not increase the 4 MiB incoming queue limit.
4. **Independent internal engine:** frame parsing, Bind/Unbind, protocol Control responses, socket Reader/Writer ownership, Enquire Link, Sequence/Pending correlation, timeout processing, once-only logical completion and Close/Done resource settlement must **not depend on the application handler returning**. These are internal **state-machine functions, not user callback invocations**, and must proceed under bounded internal resources even if an application handler blocks forever. SendResponse remains safe from a handler.
5. If **all** configured application workers are blocked, additional Application messages remain **waiting in the bounded queue**, not silently dispatched to unlimited workers; a subsequent overflow retains the Q-009/Q-010 Session-only close policy. No library can forcibly terminate an arbitrarily blocked user function. Already executing application callbacks may outlive socket closure; library-owned queued buffers, pending state and accounted resources must be reclaimed subject to the still-open API-001b terminal delivery policy.
6. Previous approvals that remain binding: goroutine-safe public Client/Server/Session methods, cross-Session isolation, single serialized TCP Writer with no frame interleaving, deterministic controlled teardown and at-most-once logical terminal state. Pinex C++ 1.5.0 **wire protocol stays unchanged**.
7. The configured `MaxConcurrentApplicationCallbacks` semantic is **approved**; the exact exported option name, **default value**, maximum validation rules, global running-worker admission and whether *user-facing* OnClose/per-request completion callbacks should share or use separate dispatch lanes are **OPEN**. Do not silently infer a default of 1 or N merely from the user's selection.

### Internal-versus-user callback separation (engineering feasibility)

- **Approved intent:** an application callback which hangs must not stop internal protocol/transport and Request/Pending timeout/close state-machine progress.
- **Design recommendation, NOT YET APPROVED as an API-001b choice:** separate callback **work classes**: (a) internal state transitions (no arbitrary user code); (b) bounded application `OnRequest` workers; (c) bounded asynchronous user notification delivery for `OnClose` and per-request completion. The latter remain **user code** and may themselves block. They cannot be guaranteed to run promptly/exactly once under arbitrary permanent stalls without additional scheduling/resource tradeoffs.
- **Open API-001b:** choose completion and lifecycle notification dispatch semantics, cancel/drop or defer unstarted callbacks on forced Close, `Done` signal and per-class ordering. The earlier forced-close Options A and B must be **reevaluated for the new parallel callback design**, not automatically approved by the user's selection of **callback concurrency Option B**.
- The number of **active** callbacks can now be N per Session; their retained payloads and stacks are separate from the Q-010 **waiting queue** 4 MiB byte budget and 256 MiB Server aggregate **queued** application bytes. Propose bounded active-callback count and memory/admission accounting before implementation; do not present these queue limits as a global RSS cap.

### Outstanding design questions

- Default concurrency (recommend a conservative value pending representative load results), independent Server-wide worker ceiling, exact public Functional Option name and count-based validation.
- Whether user-visible Request completions and OnClose execute in a separate bounded lane (and their ordering/overlap semantics).
- API-001b forced Close behavior for already-running and queued application/notification callbacks.
- PERF-003 approved bounded outstanding completion count remains binding and independent of application dispatch concurrency. Numeric pending/completion defaults still OPEN.
- No implementation, tests, benchmark, builds, Go module changes or operational actions are authorized.

**References:** [Public API design](archive/design-2026-11/NETA_GO_PUBLIC_API_001_DESIGN_2026-11-16.md), [Resource admission](archive/design-2026-11/NETA_GO_RESOURCE_ADMISSION_DESIGN_2026-11-16.md), [Async completion design](archive/design-2026-11/NETA_GO_PERF_002_003_API_001B_DESIGN_2026-11-16.md), [Handoff](HANDOFF.md).

---

## API-001b-N1 — Independent Bounded User Notification Dispatch (2026-11-16)

**Status:** CLOSED — OWNER APPROVED STRUCTURAL SEPARATION  
**Owner confirmation:** Explicit “yes” to delivering `OnClose` and Request Completion callbacks through a separate **bounded** callback path, independent of the Application `OnRequest` worker path.  
**Parent contract:** API-001b remains **PARTIALLY OPEN** for exact completion/close ordering, capacity defaults, and forced-close policy.  
**Implementation:** NOT AUTHORIZED.

### Approved contract

1. Separate three execution domains:
   - **Internal protocol/lifecycle engine:** TCP Reader/Writer, frame decode, Bind/Unbind and Enquire Link control handling, request/response correlation, timeout, once-only logical settlement, connection Close and internal resource/accounting cleanup. **Must not invoke arbitrary application/user callback inline or wait for one to return.**
   - **Application dispatch:** `OnRequest` user handlers; bounded same-Session parallelism under **Q-003-R1** with independently configurable positive concurrency (1 = serial application handlers), bounded inbound queue, existing Q-009/Q-010 overload outcomes.
   - **User notification dispatch:** `OnClose` and per-Request Completion user callbacks use a **separate bounded lane** so blocking `OnRequest` callbacks do not occupy the notification lane or prevent internal lifecycle settlement.
2. The notification lane must **not** run user callbacks on a protocol-engine goroutine, own an unbounded queue, or create an unbounded goroutine per event. It requires explicit queue/admission, worker/concurrency, memory and shutdown bounds consistent with **PERF-003**. Multiple Sessions remain independent as far as bounded resource scheduling permits.
3. A blocked application callback must not by itself block `OnClose`/completion **dispatch** or internal protocol/transport cleanup. This does **not** guarantee that a notification callback itself returns; it is still arbitrary user code and cannot be forcibly terminated by Go.
4. Internal completion outcome is settled once, irrespective of if/when a user notification executes. Preserve PERF-003's approved per-Session and Server-aggregate count-bounded pending/completion admission. No duplicate completion or extra completion slot allocation merely because a response arrived.
5. Preserve Pinex 1.5.0 wire protocol, frame-safe single Writer, Q-008 Queue Full behavior, Q-009 incoming Session-only close-on-overflow, Q-010 bounded byte admission, PERF-002 owned payload contract, and API-004 typed Functional Options.

### Explicitly OPEN at N1 approval time (historical snapshot; later decisions supersede relevant items)

- Whether `OnClose` and per-Request Completion share one notification worker pool vs have sublanes/partitions, and their exact scheduling/ordering/fairness across Sessions. **One bounded notification domain independent of the application domain is the approved minimum.**
- Notification worker-count/default/capacity configuration and aggregate safeguards; **no numeric default was approved**. Previously suggested 1024 per-Session / 65536 Server PERF-003 completion credits are still examples, not chosen values.
- Delivery policy on forced close: **API-001b Option A** cancel not-yet-started callbacks for bounded teardown vs **Option B** retain finite terminal callbacks for conditional later delivery. Neither option was selected by this approval.
- Whether transport-level `Done` and observable terminal cause are exposed, `OnClose` ordering/at-most-once invocation details, independent notification-lane congestion policy, and timing of credit release if a user notification blocks.
- Q-003-R1 application callback concurrency *default*, global active-callback ceiling; API-002 request deadline origin and other timeouts; API-003 Go module/package name.

**Next:** finish API-001b forced-close notification guarantees and numeric bounds, not implementation. No code, tests, benchmarks, builds, dependency/module changes or operational operations.

**References:** [API/performance detailed draft](archive/design-2026-11/NETA_GO_PERF_002_003_API_001B_DESIGN_2026-11-16.md), [Public API](archive/design-2026-11/NETA_GO_PUBLIC_API_001_DESIGN_2026-11-16.md), [Handoff](HANDOFF.md).

## API-001b-R2 — Forced Close / Notification Capacity Review (2026-11-16)

**Historical review status (subsequently superseded for the forced-close choice by API-001b-FC-A):** DESIGN ANALYSIS ONLY at that time. Owner-approved API-001b-N1 (independent bounded Notification lane), Q-003-R1 (configurable parallel Application handlers), PERF-003 A count-admission *model*, PERF-002 A, API-001a A and API-004 A remain unchanged. Verified `main@893b96629b69b0c67b5aaf456b3e0f178e9fc811` before this documentation-only review.

**Engineering recommendation, not approval:** prefer **API-001b forced-close Option A** (cancel not-yet-started Completion user notifications and Application work) for bounded teardown; running user callbacks cannot be stopped. Use separate per-Session Request completion credits and globally capped active workers/close-event notification capacity so reconnect churn cannot multiply unaccounted blocked goroutines. Consider a `Done`-like signal for internal transport settlement with best-effort `OnClose` after it; this ordering and all callback delivery guarantees remain **OPEN**.

**Important:** forced-close A has **NOT** been selected by the owner. Previously proposed completion limits 1024/Session and 65536/Server are **NOT approved defaults**. Notification worker counts, close-event budgets, Q-003-R1 callback concurrency default, incoming event-count cap, API-002 deadlines/Stop/reconnect and API-003 module/package path are **OPEN**.

**Design details and explicit question:** [API-001b Forced Close / Notification Review](archive/design-2026-11/NETA_GO_API_001B_FORCED_CLOSE_NOTIFICATION_REVIEW_2026-11-16.md). No Go/C++ code, module changes, tests, benchmarks or operations performed.

## API-001b-FC-A — Forced Close Option A (2026-11-16)

**Status: CLOSED / OWNER APPROVED for the forced-close disposition ONLY.** Parent **API-001b remains PARTIALLY OPEN** for Notification ordering, worker/queue ceilings, `Done`, exact OnClose scheduling and API names.

**Owner's explicit choice:** "برای API-001b Forced Close گزینه A را تأیید می‌کنم." This is a new decision subsequent to the historical preapproval comparison `API-001b-R2`. This **does NOT** mean Q-003-R1's former "Option B" or PERF-003 Option A has changed.

### Binding V1 rules

1. On **Forced Close**, atomically cease admission and settle each outstanding Request's *internal terminal result* exactly once (response, timeout, failure or Close race has a unique winner). No later peer response may revive it.
2. **Cancel all not-yet-started queued Application user callbacks and per-Request Completion user notifications**, including already-settled results that have been queued but not yet invoked. Release their library-owned queued payloads/metadata and completion credits; do not retain a deferred backlog of terminal callbacks after forced Close.
3. **Already-running user callbacks cannot be killed.** They may outlive the Session; library-owned capacity/active-worker credits that account for their execution must remain charged until return. A new Session after reconnect cannot bypass finite aggregate execution bounds.
4. The internal Reader/Writer, timers, pending registry, socket closure, resource release and once-only state settlement must **never wait for arbitrary Application or Notification callback return**. This preserves owner-approved Q-003-R1 and API-001b-N1 lane separation.
5. **Accepted Request != guaranteed user Completion invocation.** During ordinary progress, admitted Requests should receive at most one user Completion invocation, but Forced Close **may cancel an unstarted callback**. Logical settlement is exactly once internally; callback invocation is at most once, not unconditionally exactly once.
6. `OnClose` is a **best-effort, at-most-once user notification** under the previously disclosed Option A tradeoff, not an unconditional liveness guarantee when Notification work is congested or permanently blocked. Its exact ordering, capacity-admission, callback overlap and `Done` relationship remain separate **OPEN** choices.
7. Callback start versus Forced Close must have a single race resolution: if Close wins before dispatch start, cancel; if callback-start wins, it is already-running and cannot be stopped. Exact dispatch handoff mechanism is an engineering design detail, not authorization to write code.
8. Preserve approved PERF-003 A per-Session/Server completion-credit admission, Q-008/009/010 bounded queue outcomes, immutable ownership PERF-002 A, API-001a A and API-004 A. No new numeric default is approved.

**Not decided by this approval (historical snapshot):** graceful Stop/drain contract, taxonomy of conditions classified as Forced Close under API-002, `Done` publication, `OnClose` versus Completion execution ordering, single versus partitioned Notification worker domains, Application/Notification worker counts and aggregate budgets, OnClose event capacity, callback concurrency default, PERF-003 numeric credits/event count, API-002 request deadlines and reconnect, API-003 module/package path. Subsequent N-ORD2 and DONE-A entries resolve the Notification sublane and Done-publication questions; worker limits, saturation, graceful Stop and remaining API details stay open.

**Follow-on proposals (not approved):** [Forced-close review and Notification ordering/capacity analysis](archive/design-2026-11/NETA_GO_API_001B_FORCED_CLOSE_NOTIFICATION_REVIEW_2026-11-16.md) §11; [Handoff](HANDOFF.md) §24. **Documentation only; no code, tests, benchmarks, module or operational change.**

## API-001b-NORD2 — Independent Completion / OnClose Notification Sublanes (2026-11-16)

**Status: CLOSED / OWNER APPROVED — Notification class separation and cross-class overlap policy.** Parent **API-001b remains PARTIALLY OPEN** for worker/event capacities and defaults, payload-byte bounds and remaining API-002/API-003 details. Within-Completion concurrency is separately CLOSED by API-001b-CORD-B; Session Done semantics are CLOSED by API-001b-DONE-A.

**Owner's explicit selection:** N-ORD2 — Completion and OnClose execute in distinct, independently bounded Notification sublanes; OnClose may run concurrently with an already-running Completion callback from the same Session. N-ORD1 same-Session serialization across Completion and OnClose is **NOT SELECTED**.

### Binding V1 rules

1. Keep two distinct user Notification work classes:
   - **Completion sublane:** per-Request terminal result callbacks.
   - **OnClose sublane:** Session lifecycle close callback.
   Both remain separate from the bounded Application OnRequest dispatcher and from the internal protocol/lifecycle engine.
2. Completion and OnClose have **independent bounded execution capacity**. Completion callbacks cannot consume the OnClose lane's reserved active-worker capacity or block its dispatch. Separate queues and worker pools are the recommended realization; a common scheduler is acceptable only if it enforces independent per-class queue/event admission and reserved active-worker capacity. A single unpartitioned pool is not N-ORD2.
3. OnClose **may overlap** a Completion callback that already started for that same Session. No cross-class callback start/return ordering is promised. OnClose does not wait for Completion callbacks to return.
4. OnClose remains **best-effort and at-most-once**, not an unconditional delivery guarantee. It is bounded independently of Request completion credits. Forced Close A continues to cancel not-yet-started per-Request Completion callbacks; it does not kill already-running Completion or OnClose code.
5. Internal Request settlement, transport teardown, timers, registry cleanup and resource release remain independent of all three user-code classes. No goroutine-per-event, unbounded queue or waiting for arbitrary user callback return is permitted.
6. Preserve API-001b-FC-A, API-001b-N1, Q-003-R1, PERF-003 A count-admission model, PERF-002 A payload ownership, Q-008/Q-009/Q-010 outcomes and API-004 A.

### Explicitly OPEN — not approved by N-ORD2

- **Resolved by API-001b-CORD-B:** configurable positive same-Session Completion concurrency; 1 is serial, values greater than 1 permit overlap. FIFO start selection follows serialized per-Session terminal-result settlement/enqueue order, not SendRequest admission order. Callback return order is not guaranteed when concurrency is greater than 1.
- Exact Completion and OnClose worker counts, defaults, maxima, per-Session and aggregate quotas, queue/event capacities, fairness policy and validation.
- Terminal-cause accessor and Close return behavior remain open; Done visibility and OnClose eligibility ordering are resolved by API-001b-DONE-A.
- OnClose event-budget saturation policy (recommended: skip the event rather than block cleanup or allocate unbounded work).
- Completion payload-byte accounting in addition to PERF-003 count credits; active callback and user-retained payload memory are not covered by Q-010 waiting-queue byte caps.
- Per-Server / per-Client versus process-wide aggregate active-worker ceiling; graceful Stop/drain and the API-002 definition of Forced Close remain open.
- Numeric PERF-003 per-Session/Server count defaults, incoming callback event-count cap, Q-003-R1 concurrency default, API-002 timeout/reconnect/Stop and API-003 module/package.

**Follow-on worker-capacity proposal:** [Forced Close / Notification / Done / Worker Capacity review](archive/design-2026-11/NETA_GO_API_001B_FORCED_CLOSE_NOTIFICATION_REVIEW_2026-11-16.md) §11.7. Done semantics are owner-approved by API-001b-DONE-A and within-Completion concurrency by API-001b-CORD-B; worker counts/defaults, queue/event capacities, payload-byte bounds and saturation policy remain proposals/open.

**Implementation:** NOT AUTHORIZED. Documentation only; no Go/C++ code, go.mod, tests, benchmarks, builds, CI or operational changes.

## API-001b-DONE-A — Session Done Signal After Internal Teardown (2026-11-16)

**Status: CLOSED / OWNER APPROVED.** The owner explicitly selected **Option A** for Session Done semantics.

### Binding V1 contract

1. The public Session lifecycle signal is a read-only channel: **Done() <-chan struct{}**. It is closed exactly once when the Session's **internal teardown is complete**.
2. Before closing Done, the internal lifecycle must:
   - close Session admission and reject new sends/responses;
   - settle each pending Request's internal terminal result exactly once;
   - on a Forced Close path, cancel not-yet-started Application and Completion callbacks under API-001b-FC-A, releasing their queued library-owned payload/metadata and credits;
   - close/detach the transport and stop internal Reader/Writer/control loops;
   - stop Session timers, remove pending/registry state and release internal queue/accounting reservations not retained by already-running callbacks;
   - publish the immutable terminal cause/state.
3. **Done never waits for arbitrary user callback return.** Already-running Application, Completion and OnClose callbacks may outlive Done and retain their active-worker permits until they return. A running Completion also retains its PERF-003 Request completion credit until return.
4. An admitted OnClose event becomes **eligible to start only after Done has closed**. Under owner-approved N-ORD2 it may then overlap a Completion callback already running for the same Session. Done does not guarantee OnClose admission, start or return; OnClose remains best-effort/at-most-once under its separately bounded lane.
5. Done reports internal Session/transport lifecycle termination only. It does not mean every Completion ran, any callback returned, OnClose ran, or all user-retained payload memory was released.
6. This rule applies to the Session terminal transition regardless of which internal close path wins; Client/Server Stop aggregation and graceful-drain semantics remain API-002 work.

### Explicitly still OPEN

- Exported terminal-cause accessor name/signature; the terminal cause itself must already be immutable before Done closes.
- Whether Close() returns before, at, or after Done closes; Done is the observable internal-teardown signal and is not a user-callback join.
- OnClose event admission/saturation policy and numeric event/worker capacities.
- Completion concurrency policy is closed by API-001b-CORD-B; numeric defaults, Worker/event capacities and aggregate-scope details remain open.
- Client/Server Stop and drain behavior under API-002.

**Implementation:** NOT AUTHORIZED. Documentation only; no Go/C++ code, go.mod, tests, benchmarks, builds, CI or operational changes.

## API-001b-CORD-B — Configurable Same-Session Completion Concurrency (2026-11-16)

**Status: CLOSED / OWNER APPROVED.** The owner selected **C-ORD-B** for within-Completion concurrency.

### Binding V1 contract

1. Completion callback concurrency is configurable as a **positive per-Session limit**.
2. A value of **1** gives serial Completion callback execution for that Session. Values greater than 1 permit multiple Completion callbacks from the same Session to overlap.
3. The Session's Completion dispatcher preserves FIFO callback **start selection** by the order in which the internal engine serializes terminal-result settlement/enqueue for that Session. This is **not** SendRequest admission order: network responses may arrive and settle out of request order.
4. With concurrency greater than 1, callback return/completion order is **not guaranteed** to match FIFO start order. Applications sharing mutable state between Completion callbacks must synchronize that state themselves.
5. The configured per-Session limit is always intersected with a finite aggregate active Completion-worker ceiling for the owning Client/Server resource domain. It must never create an unbounded goroutine per Request or bypass the aggregate ceiling.
6. Completion lifecycle admission continues to consume the existing PERF-003 Request credit from before SendRequest acceptance through pending, queued and running Completion callback until return or cancellation. A separate active Completion-worker permit is held only while the user callback is physically running.
7. N-ORD2 remains binding: Completion and OnClose use independent bounded sublanes; OnClose may overlap a running Completion after Done has closed. Forced Close A cancels not-yet-started Completion callbacks on a Forced Close path; already-running callbacks continue and retain their active worker and Request credit until return.

### Explicitly still OPEN

- Completion concurrency numeric default, minimum/maximum public configuration bounds and exact exported option name.
- Active Completion-worker counts and aggregate ceilings; whether a process-wide ceiling is needed in addition to per-owning-Client/Server limits.
- Completion event/queue capacities, OnClose event saturation disposition and payload-byte/frame-size accounting.
- Terminal-cause accessor name/signature and Close() return timing; API-002 Stop/drain/reconnect semantics; API-003 module/package path.

**Implementation:** NOT AUTHORIZED. Documentation only; no Go/C++ code, go.mod, tests, benchmarks, builds, CI or operational changes.


---

## WORKER-001 — Owner-Scoped Worker Capacity (2026-11-16)

**Status: CLOSED / OWNER APPROVED — OPTION A.**  
**Owner selection:** “برای WORKER-001 گزینه A را تأیید می‌کنم.”  
**Implementation:** NOT AUTHORIZED.

### Binding V1 contract

1. Every Client instance owns an independent callback-resource/worker-capacity domain.
2. Every Server instance owns an independent callback-resource/worker-capacity domain.
3. All Sessions owned by one Server share that Server instance's aggregate callback-worker budgets.
4. All reconnect generations of one Client share that Client instance's aggregate callback-worker budgets.
5. A callback already started in a retired Session generation remains charged to its owning Client/Server active-worker capacity until the callback returns. Reconnect must not reset or bypass that charge.
6. Independent Client and Server instances do not consume each other's worker permits. V1 does not require a hidden process-global callback pool or process-global active-worker ceiling.
7. This decision fixes the **ownership scope only**. It does not select physical worker-pool layout, per-class aggregate-cap policy, numeric worker counts/defaults, queue/event limits, payload-byte bounds, public option names or OnClose saturation behavior.

### Rationale

Instance-scoped capacity preserves isolation between unrelated Client/Server instances, avoids hidden cross-instance contention and keeps the hot path free from a mandatory process-global worker admission point. Retired callbacks remain charged to the same owner, so reconnect churn cannot manufacture additional capacity.

**Detailed design:** [Worker Capacity & Resource Accounting Design](archive/design-2026-11/NETA_GO_WORKER_CAPACITY_RESOURCE_ACCOUNTING_DESIGN_2026-11-16.md).  
**Next at the time (resolved by the following WORKER-002 entry):** explicit owner-wide active-worker ceilings were subsequently approved. No numeric defaults were implied.

---

## WORKER-002 — Independent Owner-Wide Active Worker Ceilings (2026-11-16)

**Status: CLOSED / OWNER APPROVED — OPTION A.**  
**Owner selection:** “برای WORKER-002 گزینه A را تأیید می‌کنم.”  
**Implementation:** NOT AUTHORIZED.

### Binding V1 contract

Each Client instance and each Server instance MUST have three independently configurable aggregate active-worker ceilings, one per user callback class:

1. **Application:** active `OnRequest` callbacks.
2. **Completion:** active per-Request Completion callbacks.
3. **OnClose:** active Session `OnClose` callbacks.

Rules:

- A Session's configured concurrency is intersected with the remaining active capacity of its corresponding owner/class ceiling. Neither setting can be bypassed by the other.
- Capacity is class-isolated: Application, Completion and OnClose cannot borrow, consume or steal one another's active-worker permits.
- The ceiling counts callbacks physically executing, not queued events. Each class's waiting/event population remains bounded separately under its own admission contract.
- Owner scope follows WORKER-001: all Sessions of one Server share its class ceilings; all reconnect generations of one Client share its class ceilings. Started callbacks from retired Session generations continue consuming the corresponding owner/class active permit until return.
- Independent Client/Server instances remain independent. No process-global active-worker ceiling is introduced by this decision.
- Physical pool layout, lazy worker lifecycle, public option names, numeric defaults/minimums/maximums and queue/event limits are not selected here.

### Rationale

Explicit class ceilings make the upper bound independent of current Session count, prevent one callback class from consuming another class's execution reserve, and keep reconnect churn from multiplying active work. They also make resource sizing and overload analysis explicit. The cost is three additional configuration dimensions per Client/Server; this does not require eagerly creating all worker goroutines.

**Detailed design:** [Worker Capacity & Resource Accounting Design](archive/design-2026-11/NETA_GO_WORKER_CAPACITY_RESOURCE_ACCOUNTING_DESIGN_2026-11-16.md) §§3–8.  
**Next:** WORKER-003 — OnClose event-budget saturation and whether a close notification is skipped or protected by admission-time reservation. No numeric defaults are implied.

---

## WORKER-003 — OnClose Event-Budget Saturation (OPEN; RECOMMENDATION ONLY)

**Status: OPEN — no owner selection yet.**  
**Implementation:** NOT AUTHORIZED.

WORKER-002 bounds physically active OnClose callbacks but does not bound queued events waiting behind blocked workers. A separate owner-scoped event budget is required. It should count queued + running OnClose events, with at most one event per Session. Events from old Client reconnect generations remain charged to the same Client owner until callback return.

### Option A — skip the new event when the event budget is full (RECOMMENDED)

After Session `Done` closes, attempt a nonblocking reservation from the owning Client/Server OnClose event budget. If it succeeds, enqueue the event; it may start only after Done and when an OnClose active-worker permit is available. If the event budget is full, permanently skip this invocation: no retry, no overflow goroutine and no delay to Done/internal cleanup. Started callbacks hold both active-worker and event credits until return. This is consistent with the approved best-effort/at-most-once OnClose contract.

### Option B — reserve one event credit before admitting each Session

Reserve a future OnClose event credit when admitting a Session. Convert it to a queued/running event when the Session closes and release it after callback return. If no reservation is available, reject/defer new Server Session admission or Client reconnect. This gives admitted Sessions a stronger OnClose delivery guarantee but couples connection availability to OnClose callback progress; permanently blocked callbacks can exhaust reservations and stop future admission. Pre-bind, rejected Bind, reconnect and sessions without an OnClose handler need additional rules.

### Recommendation and owner decision

Recommend **Option A**: a nonblocking skip on saturation. N-ORD2 and DONE-A already make OnClose independent and best-effort; transport admission should not depend on arbitrary user callback progress.

**Owner decision requested:** choose Option A (skip OnClose on event-budget saturation) or Option B (reserve at Session admission and backpressure new Sessions/reconnects). No numeric event-budget default is part of this decision.

---

## WORKER-003 — OnClose Event-Budget Saturation (2026-11-16)

**Status: CLOSED / OWNER APPROVED — OPTION A.**  
**Owner selection:** “گزینه A” (skip new OnClose event on saturation).  
**Implementation:** NOT AUTHORIZED.

### Binding V1 contract

1. OnClose event admission is best-effort and at-most-once per Session.
2. The owning Client/Server has a separate bounded OnClose event budget. Its usage counts **queued + currently executing** OnClose events, not merely waiting events.
3. After Session `Done` closes, if an OnClose callback is configured, the engine makes one nonblocking attempt to reserve one event credit from the owning instance.
4. If reservation succeeds, the event is queued and may execute when an OnClose active-worker permit is available. The event credit remains held from admission through callback return, including while queued.
5. If reservation fails because the event budget is full, that Session's OnClose callback is skipped permanently. No retry, overflow goroutine, hidden queue or wait is permitted.
6. A started OnClose callback holds both its WORKER-002 active-worker permit and its event credit until return. A queued event holds its event credit until it starts and returns.
7. Skipping OnClose never delays or changes Session `Done`, terminal cause, socket closure, internal cleanup, reconnect eligibility or Application/Completion capacity. It does not consume PERF-003 Request credits.
8. All reconnect generations of one Client share the same OnClose event budget under WORKER-001. A retired generation's queued/running OnClose event remains charged until callback return.
9. No numeric event-budget default, public option name or overflow diagnostic API is selected here.

### Rationale

This preserves transport and internal-engine liveness when user OnClose callbacks block forever. It follows N-ORD2/DONE-A's independent, best-effort OnClose contract and avoids coupling connection admission/reconnect to arbitrary user callback progress. The explicit queued+running event count prevents unbounded retained Session references and event metadata.

**Detailed design:** [Worker Capacity & Resource Accounting Design](archive/design-2026-11/NETA_GO_WORKER_CAPACITY_RESOURCE_ACCOUNTING_DESIGN_2026-11-16.md) §10.  
**Next:** WORKER-004 — choose the logical execution-pool topology: three class-isolated worker pools versus a shared owner scheduler with strict per-class active reservations. Numeric capacities remain open.


## WORKER-004 — Three Class-Isolated Worker Pools (2026-11-16)

**Status: CLOSED / OWNER APPROVED — OPTION A.**  
**Implementation:** NOT AUTHORIZED.

### Binding V1 contract

1. Every Client instance and every Server instance owns three logically and physically isolated callback worker pools: Application, Completion and OnClose.
2. Each class pool has its own scheduler, ready-session/work queue, dispatch path, lock domain and wake-up mechanism. A common internal worker-loop implementation may be reused, but the pools must not share execution capacity, queues, scheduler locks or wake-up state.
3. Workers are created lazily when dispatchable work exists and no reusable idle worker in that same class is available. No worker is created per Request, frame or callback.
4. A worker executes one callback synchronously at a time and is reusable only within its own class pool. It never executes work belonging to another callback class.
5. The number of worker goroutines in a class is bounded by that class's configured WORKER-002 active-worker ceiling. An idle worker does not hold an active-callback permit, but its goroutine and stack remain part of the bounded worker footprint.
6. A blocked callback occupies only a worker in its own class. Saturation or permanent blocking in Application must not occupy Completion or OnClose workers; Completion must not occupy Application or OnClose workers; OnClose must not occupy either other class.
7. The internal protocol/transport engine remains outside all three user-callback pools and must not wait for arbitrary user callback return.
8. WORKER-002 owner-wide active ceilings, per-Session concurrency intersections, WORKER-001 owner scope and retired-generation accounting remain binding. Client reconnect does not create a new pool or reset old callback charges.
9. Independent Client/Server instances remain isolated. No mandatory process-global worker pool or process-global callback ceiling is introduced.
10. Pool lifecycle, scheduling and resource accounting are independent per class even if implementation code for worker loops or small internal primitives is shared.

### Rationale and performance consequences

Three independent pools provide the strongest protection against cross-class head-of-line blocking. A permanently blocked Application handler cannot consume the goroutines or scheduler path required for Completion or OnClose. Separate queues, locks and wakeups reduce cross-class lock contention and keep the hot dispatch path easier to reason about.

The cost is that idle workers cannot be borrowed by another class, and each owner has three pool lifecycle domains. Lazy creation is mandatory to avoid eagerly paying the sum of all configured ceilings. Idle-worker retirement is a separate WORKER-005 decision.

### Rejected alternative

Option B — one shared owner worker pool with strict per-class active reservations — is not selected for V1. Although it can reuse idle goroutines across classes, it introduces a shared dispatch/wakeup/lock path and additional cross-class scheduling/fairness complexity. That trade-off is not justified when arbitrary user callbacks may block indefinitely.

**Detailed design:** [Worker Capacity & Resource Accounting Design](archive/design-2026-11/NETA_GO_WORKER_CAPACITY_RESOURCE_ACCOUNTING_DESIGN_2026-11-16.md) §11.  
**Next:** WORKER-005 — Worker Lifecycle and Idle Worker Retirement. Numeric worker ceilings, idle timeout defaults, queue/event limits and payload-byte limits remain open.


## WORKER-005 — Finite Idle Worker Retirement (2026-11-16)

**Status: CLOSED / OWNER APPROVED — OPTION B.**  
**Owner selection:** “برای WORKER-005 گزینه B را تأیید می‌کنم.”  
**Implementation:** NOT AUTHORIZED.

### Binding V1 contract

1. Each Client/Server owner retains the three class-isolated WORKER-004 pools. Workers are still created lazily and reused only within their own class.
2. After a callback returns, if its class pool has no dispatchable work for that worker, the worker may enter Idle and start that class's finite idle-grace timeout.
3. If work arrives before expiry, the idle worker is reused. If the timeout expires and no dispatchable work exists, the worker atomically removes itself from the pool's worker count and exits.
4. The default warm-idle floor is **zero**: after sufficient inactivity, a class pool may return to zero idle worker goroutines. A nonzero warm floor is not part of the approved V1 default.
5. Idle timeout is independently configurable for Application, Completion and OnClose. Its numeric default and allowed range are deferred to WORKER-009.
6. A worker executing user code is not idle and must never be retired, interrupted or have its active permit released due to the idle timeout. A permanently blocked callback remains charged until it actually returns.
7. Retirement does not discard queued work or release Application queue-byte/event charges, Completion Request credits, OnClose event credits or any other work-item ownership. These are released only by their own lifecycle transitions.
8. Enqueue versus retirement must have one linearization point. If enqueue wins, an idle worker is woken/reused; if retirement wins, the pool's worker count is decremented before exit and enqueue/dispatch observes the new count and creates a replacement as needed. No lost wakeup, stranded ready Session or over-ceiling worker creation is permitted.
9. The idle timeout starts only after callback return and after the worker has established that no dispatchable work is available. It does not bound callback duration.
10. The implementation must not create a goroutine per idle timeout or a process-global reaper. Reusable timer/wait state is preferred; repeated idle cycles should avoid unnecessary timer allocation.
11. Owner Stop/Close and active-worker drain/cancellation semantics remain API-002; WORKER-005 does not decide them.

### Rationale

Finite idle retirement prevents long-lived owners from retaining their historical peak number of worker goroutines and stacks indefinitely. A zero warm-idle floor gives predictable quiescent resource usage across many independent Client/Server owners. A finite grace period still permits reuse during short gaps, trading a possible cold-start cost after long inactivity for lower idle memory and goroutine retention.

**Detailed design:** [Worker Capacity & Resource Accounting Design](archive/design-2026-11/NETA_GO_WORKER_CAPACITY_RESOURCE_ACCOUNTING_DESIGN_2026-11-16.md) §12.  
**Next at that time:** WORKER-006 (subsequently approved as Option A; see the WORKER-006 decision below). Numeric idle timeout defaults/ranges remain open for WORKER-009.

---

## WORKER-006 — Fair Scheduling Between Sessions (OWNER APPROVED, OPTION A, 2026-11-16)

**Status: CLOSED / OWNER APPROVED — OPTION A.**  
**Owner selection:** “برای WORKER-006 گزینه A را تأیید می‌کنم.”  
**Implementation:** NOT AUTHORIZED.

### Binding V1 contract

1. Each of the three independent callback-class pools (Application, Completion and OnClose) schedules eligible Sessions using its own FIFO round-robin ready-Session queue.
2. Each Session may have at most one ready node in a given class pool. The node is reusable and represents the Session's eligibility, not an individual callback.
3. A worker selects one callback from the head Session's per-Session FIFO queue per turn. If the Session still has queued work and a free per-Session concurrency slot, its ready node moves to the tail. It does not drain its entire backlog in one turn.
4. If the Session has no queued work, remove/clear its ready state. If its per-Session concurrency limit is full, it is temporarily ineligible; when a callback returns, the Session is re-evaluated and, if work remains, re-enters at the tail.
5. Preserve FIFO callback-start selection within each Session. For Completion, C-ORD-B remains binding: order is the internal engine's serialized terminal-result settlement/enqueue order, not SendRequest admission order. When Completion concurrency is greater than one, callback return order remains unspecified.
6. Fairness is scoped to continuously eligible Sessions within one owner and one callback class. It does not guarantee equal CPU time or preempt already-running callbacks.
7. Application, Completion and OnClose ready queues, locks and wake-up state remain physically independent under WORKER-004. No cross-class scheduling or capacity borrowing.
8. No scheduler lock is held while invoking user code. Dispatch and ready-node rotation use bounded critical sections. No per-callback goroutine or per-turn heap allocation is required; ready nodes are reusable per Session/class.
9. A Session's eligibility, callback start and Forced Close cancellation must retain the existing single linearization boundary. A callback cancelled before start is never dispatched; a callback whose start wins retains its active permits until return.
10. The round-robin policy does not change WORKER-001 owner scope, WORKER-002 active ceilings, WORKER-003 OnClose event saturation, WORKER-004 pool isolation or WORKER-005 idle retirement.

### Rationale and performance consequences

One callback per eligible Session turn prevents a continuously busy Session from draining all available dispatch opportunities ahead of other ready Sessions. A single reusable ready node per Session/class bounds scheduler metadata by the Session population rather than callback volume. O(1) queue rotation is possible with a per-class FIFO ready list and a short isolated lock domain.

The policy gives dispatch fairness, not CPU-time fairness: a slow callback remains non-preemptive and occupies its own class worker until return. Weighted/quantum scheduling would add configuration and could increase tail latency for low-volume Sessions without guaranteeing CPU fairness.

### Rejected alternatives

- **Option B — weighted round-robin / configurable per-Session quantum:** not selected. It adds public policy and scheduling state; callback-count weights cannot guarantee CPU-time fairness and large quanta worsen tail latency.
- **Option C — global FIFO by enqueue time:** not selected. A high-volume Session can flood the queue and delay sparse Sessions; enqueue-volume order is not Session fairness.

**Detailed design:** [Worker Capacity & Resource Accounting Design](archive/design-2026-11/NETA_GO_WORKER_CAPACITY_RESOURCE_ACCOUNTING_DESIGN_2026-11-16.md) §13.  
**Next:** WORKER-007 — Queue Capacity and Event Capacity. Numeric limits and safe defaults remain open for WORKER-009.

---

## WORKER-007 — Queue Capacity and Event Capacity (OWNER APPROVED, OPTION A, 2026-11-16)

**Status: CLOSED / OWNER APPROVED — OPTION A.**  
**Owner selection:** “گزینه A”  
**Implementation:** NOT AUTHORIZED.

### Binding V1 contract

1. Add a configurable incoming Application callback-frame count ceiling per Session, alongside the existing incoming byte ceiling. It bounds admitted inbound Stream Request events waiting to start an Application callback. A matching Stream Response destined for a Completion callback is already bounded by its PERF-003 Request credit and must not acquire a duplicate Completion event-count credit.
2. Add a configurable outgoing Application frame count ceiling per Session, alongside the existing outgoing byte ceiling. It covers every admitted Application frame, including the frame currently owned by the Writer, until the full frame is written or definitively discarded.
3. Add one configurable Server-aggregate queued Application frame count ceiling covering the combined incoming and outgoing queued Application frame populations. It is distinct from the already-approved aggregate queued-frame byte ceiling. It is a Server scope; Client reconnect generations continue to share Client-owned capacity according to WORKER-001 and the later payload accounting contract.
4. Incoming count admission is reserved before the body is allocated/read once the fixed header has established a valid Application Request frame. The count remains held while the frame is waiting to start its Application callback and is released at the callback-start linearization point. The in-progress Reader reservation must not create an unbounded or unaccounted frame.
5. If the incoming per-Session count or Server aggregate count cannot admit a valid Request frame, close only the originating Session under the already-approved Q-009/Q-010 overload policy. Do not drop, pause/resume, or defer without bound.
6. If the outgoing per-Session count or Server aggregate count is full, reject the new Send immediately with Queue Full, keep the Session connected, and create no pending/sequence state or transmitted frame for a rejected SendRequest.
7. Keep the existing byte limits independent: outgoing 4 MiB per Session (Q-008), incoming 4 MiB per Session (Q-010), and 256 MiB aggregate queued Application frame bytes per Server (Q-010). The aggregate byte budget covers incoming + outgoing queued Application frames. A frame is charged to exactly one queued owner bucket at a time.
8. Completion count remains the PERF-003 per-Session and Server-aggregate Request credit covering the complete Request lifecycle through callback return/cancellation. Do not add a second Completion event-count ceiling or reserve another credit on terminal settlement.
9. OnClose count remains the WORKER-003 owner-scoped event budget covering queued + running OnClose events. Do not add a second OnClose queue/event count.
10. Control-PDU headroom remains separate at the existing configurable 4 KiB per Session. Do not merge Control, Application or Completion populations into one cross-class event queue/budget.
11. All count limits are lazy admission ceilings, not eager preallocation. Numeric defaults, valid ranges, public option names and maxima remain deferred to WORKER-009/API-004.

### Rationale and performance consequences

Byte-only limits do not adequately bound queue-node and event metadata for tiny or empty frames. Per-Session counts isolate noisy peers; the Server aggregate count prevents the sum of many individually compliant Sessions from producing an unbounded queued-frame population. Reusing PERF-003 and WORKER-003 credits avoids duplicate Completion/OnClose accounting.

The additional hot-path cost is a bounded count reservation/release alongside byte admission. The Server aggregate count is a shared cache-line/counter and may contend under high fan-in; implementation should keep the reservation path short and avoid a long-held lock. Any sharding/token-cache optimization requires later measurements and must preserve a strict aggregate ceiling.

**Detailed design:** [Worker Capacity & Resource Accounting Design](archive/design-2026-11/NETA_GO_WORKER_CAPACITY_RESOURCE_ACCOUNTING_DESIGN_2026-11-16.md) §14.  
**Next:** WORKER-008 — Resource Accounting and Payload Memory Ceiling.

---

## WORKER-008 — Resource Accounting and Payload Memory Ceiling (OWNER APPROVED, OPTION A, 2026-11-17)

**Status: CLOSED / OWNER APPROVED — OPTION A.**  
**Owner selection:** “A”  
**Implementation:** NOT AUTHORIZED.

### Binding V1 contract

1. Maintain two independent retained-payload byte ledgers: **Application** and **Completion**. Each has a per-Session ceiling and an aggregate per-owner ceiling. Owner scope follows WORKER-001: each Client and each Server has its own budgets; all reconnect generations of a Client share the same owner budget.
2. **Application retained bytes** cover inbound Stream Request frame storage from validated-header reservation and before body allocation, through body assembly, waiting callback queue and active OnRequest callback until callback return or cancellation. They also cover outbound private serialized Application frame storage from accepted Send admission through full Writer completion or definitive discard.
3. **Completion retained bytes** cover a matched Stream Response frame from before body allocation through queued Completion delivery and active Completion callback until callback return or Forced Close A cancellation. PERF-003 Request credits remain a separate count/lifecycle ledger; the Completion byte ledger does not create another event credit.
4. A started callback retains its payload-byte charge until actual return, even after Session Done, socket teardown or Client reconnect. An unstarted callback cancelled by Forced Close A releases its library-owned payload and its existing queue/Request credits exactly once.
5. A payload moving from an incoming queue to an active OnRequest callback releases only the waiting-queue byte/count charges at the callback-start linearization point. Its retained Application byte charge follows the same owned buffer until callback return. Moving an outgoing frame from FIFO to the single Writer releases no byte/count charge; release occurs only after full Write or definitive discard.
6. The outgoing private frame is charged by its full serialized frame length, including the 10-byte Pinex header, consistently with Q-008. Incoming Stream Request and Response reservations use the declared full frame length conservatively even if the final user-visible allocation stores only the body.
7. Reserve the declared destination byte budget and applicable queue/count admission before allocating or reading the body. A partial body read holds its full declared reservation; read failure, invalidation or close releases it exactly once. An oversized declared frame is rejected before body allocation.
8. The existing Q-008/Q-009/Q-010 queue byte/count ceilings remain independent admission sub-limits. They are not added to retained-payload ledgers to estimate physical RSS: the same frame may be subject to multiple independent ceilings, but it is one physical buffer and must not be double-counted in any single memory total.
9. After the outgoing frame is fully written, the original request payload storage is released. Pending correlation retains only required Request metadata, not a duplicate outgoing payload.
10. Unknown/late Stream Responses with no live Pending Request do not resurrect a Request or create Completion work; they are handled by the bounded protocol discard/close policy, not retained as an unowned Completion payload.
11. Control PDU storage remains in its separate Q-010 per-Session 4 KiB reserve. OnClose has no payload ledger under the current API. No maximum queue or payload capacity is eagerly preallocated.
12. The library never recycles or pools an inbound backing array after it is exposed to user code. If the application retains that slice after callback return, that retention is outside the library-enforceable byte ceiling.
13. **Completion retained-byte admission failure — OWNER APPROVED OPTION A (2026-11-17):** if a syntactically valid, in-limit Response matches a live Pending Request but its declared full frame length cannot reserve either the Session or owner Completion retained-byte budget, do not allocate/read the Response Body into a payload buffer and do not close the Session solely for this capacity failure. Drain exactly the declared Body length through one small fixed-size scratch buffer whose memory is independent of the declared Body length. After a complete drain, if this Request still wins terminal settlement, enqueue its normal Completion callback with no Response payload and a typed terminal Resource Capacity error. Keep the Session open. The existing PERF-003 Request credit remains held until that Completion callback returns or is cancelled under Forced Close A; no second Completion/event credit is created. If timeout/close/another terminal event wins while draining, it remains the sole settlement; after a successful drain, do not deliver a duplicate Resource Capacity callback. If the drain fails because of EOF, timeout/read error or concurrent transport close, close the Session under the existing transport-error/Forced Close policy; do not also emit the Resource Capacity completion. The drain is limited by the validated frame maximum and existing Reader/deadline policy; exact timeout behavior remains API-002 work. Oversized or malformed frames continue to follow the protocol-error policy, not this capacity path.

### Rationale and performance consequences

Two class-separated ledgers provide a direct finite bound for payload memory retained by user callback work without introducing a counter for every lifecycle stage. Per-Session limits isolate a single noisy Session; aggregate Client/Server limits prevent reconnect generations or many Sessions from multiplying the owner's budget. Queue-to-active transfer is a release of queue-only admission, not a release/re-reservation of the underlying payload bytes.

The hot path adds a bounded reservation/release alongside queue/count admission. Session-local and owner counters must be updated with short race-safe operations; no owner lock may be held during user code or network I/O. Any future sharding must preserve a strict aggregate ceiling. These ledgers bound library-owned frame/payload storage, not process RSS, allocator fragmentation, Go metadata/stacks, kernel buffers or memory retained by the application.

### Explicitly unresolved; must close before Architecture Freeze

- The exact C++ Pinex 1.5.0 inbound maximum is source-verified as 1 MiB total Frame including the 10-byte header (1,048,566-byte maximum Body), against pinned develop HEAD `f7bd1eb779baff0d10e624f20522df345e6ee747`. Go/C++ cross-language confirmation and golden-frame execution remain pending; see PROTOCOL-001 below.
- Numeric retained-byte ceilings, count defaults, worker ceilings and valid ranges are now closed by WORKER-009A/B/C. Exact exported option identifiers remain API-001 public-surface work.

**Detailed design:** [Worker Capacity & Resource Accounting Design](archive/design-2026-11/NETA_GO_WORKER_CAPACITY_RESOURCE_ACCOUNTING_DESIGN_2026-11-16.md) §15.  
**Next:** WORKER-009 — Defaults, Valid Ranges and Public Configuration Limits.

---

## WORKER-009 — Defaults, Valid Ranges and Public Configuration Limits

**Status:** WORKER-009A, WORKER-009B1, WORKER-009B2, WORKER-009B3 and WORKER-009C CLOSED / OWNER APPROVED; WORKER-009C is OPTION A.  
**Implementation:** NOT AUTHORIZED.

### 1. Scope and decomposition

WORKER-009 establishes zero-configuration defaults and finite validation boundaries without weakening the bounded-resource contracts.

- **WORKER-009A — CLOSED:** derive the three owner active-worker defaults from GOMAXPROCS; keep other resource quotas fixed and finite.
- **WORKER-009B1 — CLOSED / OWNER APPROVED:** per-Session Application/Completion callback concurrency defaults and independent idle-retirement grace defaults for all three worker classes.
- **WORKER-009B2 — CLOSED / OWNER APPROVED:** OnClose event-credit, Application frame-count and outstanding Request-credit defaults; see §3.2 for the six approved V1 defaults.
- **WORKER-009B3 — CLOSED / OWNER APPROVED, OPTION A:** retained Application and Completion payload-byte defaults.
- **WORKER-009C — CLOSED / OWNER APPROVED / OPTION A:** explicit configuration hard maxima, valid ranges, cross-field constraints and semantic Functional-Option mapping.

The existing Q-008/Q-010 defaults remain binding and are not reopened. B1, B2 and B3 defaults are owner approved. WORKER-009C hard maxima and validation boundaries are now approved in §3.4.

### 2. WORKER-009A — CPU-derived worker defaults (OWNER APPROVED OPTION A, 2026-11-17)

The owner approved Option A.

At Client/Server effective-configuration construction, capture:

`P = max(1, runtime.GOMAXPROCS(0))`

Resolve the default owner-wide active-worker ceilings once:

| Worker class | Approved default formula | Default cap |
|---|---:|---:|
| Application | `min(max(4, 4 × P), 128)` | 128 |
| Completion | `min(max(2, 2 × P), 64)` | 64 |
| OnClose | `min(max(2, P), 32)` | 32 |

Binding interpretation:

1. These are per-Client or per-Server owner-wide active-worker ceilings, independently maintained for the three physically isolated callback classes.
2. The formula is resolved once when effective configuration is built and is immutable for that Client/Server lifetime. A later CPU quota or GOMAXPROCS change does not resize a live owner.
3. Worker goroutines remain lazy, reused only within their class, and subject to WORKER-005 finite idle retirement with zero warm-idle floor. The formula is a ceiling, not eager goroutine preallocation.
4. Per-Session callback concurrency is a separate limit and intersects the remaining owner/class ceiling. WORKER-009A does not decide the per-Session concurrency default.
5. The values 128/64/32 are caps on the CPU-derived **defaults**. They are not approved hard maxima for explicit user overrides; those belong to WORKER-009C.
6. All queue, event, Request-credit and retained-payload byte quotas remain fixed finite defaults independent of P. They remain separately configurable through API-004 Functional Options.
7. No live adaptation, hot reload, process-global worker pool or process-global worker ceiling is introduced.

Illustrative resolved values:

| P | Application | Completion | OnClose |
|---:|---:|---:|---:|
| 1 | 4 | 2 | 2 |
| 2 | 8 | 4 | 2 |
| 4 | 16 | 8 | 4 |
| 8 | 32 | 16 | 8 |
| 16 | 64 | 32 | 16 |
| 32 or more | 128 | 64 | 32 |

### 3. WORKER-009B — numeric defaults (B1/B2/B3 OWNER APPROVED)

The following matrix records owner-approved WORKER-009B1/B2/B3 defaults. The formulas in §2 and all values in §§3.1–3.3 are owner approved; hard maxima and validation ranges remain WORKER-009C.

#### 3.1 WORKER-009B1 — per-Session concurrency and idle retirement (OWNER APPROVED, 2026-11-17)

| Setting | Approved default | Scope | Reason |
|---|---:|---|---|
| Application callback concurrency | 1 | Per Session | Preserves serial behavior by default; users opt into overlap explicitly |
| Completion callback concurrency | 1 | Per Session | Preserves FIFO callback-start order without overlap by default |
| Application worker idle grace | 30s | Application pool per owner | Reuses workers across short traffic gaps |
| Completion worker idle grace | 30s | Completion pool per owner | Avoids churn during response bursts |
| OnClose worker idle grace | 30s | OnClose pool per owner | Gives close bursts a reuse window while retaining finite retirement |

**Owner approval (2026-11-17):** the owner approved all five values in this table. Concurrency defaults of 1 preserve serial callback execution within each Session; higher positive values remain configurable and are still intersected with the owner-wide class ceiling. Completion callback start selection remains FIFO; when Completion concurrency is raised above 1, callback return order is not guaranteed under C-ORD-B. Each class's 30s grace is independently configurable and starts only after a callback returns and the worker has no dispatchable work. It never interrupts a running callback. WORKER-005's zero warm-idle floor, class isolation and enqueue-versus-retirement linearization remain binding. Explicit zero is invalid for these positive grace settings.


The already-approved zero warm-idle floor remains in force. The grace period starts only after a worker returns from user code and has no dispatchable work; it never interrupts a running callback.

#### 3.2 WORKER-009B2 — event, frame-count and Request-credit defaults

| Setting | Approved default | Scope | Accounting and saturation |
|---|---:|---|---|
| OnClose event credits | 1,024 | Per Client/Server owner | Queued + running; on saturation permanently skip the new OnClose per WORKER-003 |
| Incoming Application frame count | 256 | Per Session | Reader reservation + waiting Request callback frames; if admission fails, close only that Session |
| Outgoing Application frame count | 256 | Per Session | Includes current Writer-owned frame until full Write/discard; fail fast with Queue Full |
| Aggregate queued Application frame count | 65,536 | Per Server | Combined incoming + outgoing queued frames; incoming overflow closes offender, outgoing overflow returns Queue Full |
| Outstanding Request credits | 128 | Per Session | Full async Request lifecycle through Completion callback return/cancellation |
| Aggregate outstanding Request credits | 32,768 | Per Client/Server owner | Same Request credits; no duplicate Completion event credit |

Rationale: count limits protect tiny/empty-frame metadata that byte budgets alone do not bound. The 1,024 OnClose event budget matches the approved 1,024 bound-Session default for a single close wave, while remaining finite across churn and permanently blocked callbacks. The 65,536 Server frame ceiling limits the aggregate population independently of the per-Session 256 ceilings. PERF-003 Request credits remain the sole Completion lifecycle/count mechanism; no second Completion event credit is created.

**Owner approval (2026-11-17):** the owner approved all six defaults in §3.2 (Option A). OnClose credits count queued + running events per Client/Server owner and saturation permanently skips the new OnClose event under WORKER-003. Incoming count reserves after a valid fixed header and before body allocation/read; it covers the in-progress Reader reservation plus waiting Request callback frames and is released at callback start. If either the Session or Server incoming count cannot admit the frame, close only that Session. Outgoing count includes the Writer-owned frame until full Write or definitive discard; local or Server aggregate exhaustion returns Queue Full without closing the Session or creating Pending/Sequence state. The Server aggregate frame count covers incoming + outgoing queued Application frames, not a second physical population. Outstanding Request credits are reserved before accepting callback-based SendRequest and remain through response wait, terminal settlement, queued Completion and active Completion callback until callback return or permitted cancellation. The per-Session limit is 128; the aggregate limit is 32,768 per Client/Server owner, shared by all Server Sessions and all Client reconnect generations. A saturated Request-credit admission rejects the new request before enqueue/transmission with a typed capacity error; it does not close the Session. SendNoWait and SendResponse do not consume Request credits. All six limits are independently configurable, lazy admission ceilings (not preallocation), and explicit zero is invalid. The aggregate frame-count and Request-credit defaults are intentionally lower than the sum of their theoretical per-Session ceilings; no cross-field requirement forces aggregate capacity to equal or exceed the product of Session count and local capacity. These defaults do not set WORKER-009C hard maxima.

#### 3.3 WORKER-009B3 — retained-payload byte defaults (OWNER APPROVED OPTION A, 2026-11-17)

| Setting | Approved default | Scope | Accounting |
|---|---:|---|---|
| Retained Application bytes | 16 MiB | Per Session | Inbound Request payload from header reservation through callback return/cancellation, plus outbound private frame through full Write/discard |
| Aggregate retained Application bytes | 512 MiB | Per Client/Server owner | All library-owned Application payloads across that owner's Sessions and reconnect generations |
| Retained Completion bytes | 16 MiB | Per Session | Matched Response payload from header reservation through Completion callback return/cancellation |
| Aggregate retained Completion bytes | 256 MiB | Per Client/Server owner | All library-owned Completion payloads for that owner |

Rationale:

- The 16 MiB Application Session ceiling provides headroom beyond the independent 4 MiB incoming and 4 MiB outgoing queue-byte limits for active callbacks and in-progress frames. Those queue limits remain independent admission sub-limits; they are not added to the retained-byte ledger as separate physical buffers.
- The 512 MiB Application owner ceiling is twice the existing 256 MiB Server queued-Application-byte default, leaving bounded headroom for active/in-progress Application payloads. It is not an RSS limit.
- The earlier 4 MiB Completion-per-Session draft is superseded by the approved 16 MiB default. Against the source-verified 1 MiB total-frame maximum, 4 MiB would permit only four maximum-size Response payloads for one Session. 16 MiB is a less restrictive bounded burst allowance; the 256 MiB owner ceiling still caps aggregate Completion payload retention.
- These values are admission ceilings, not preallocations. User-retained inbound payload after callback return remains outside the library-owned retained-byte ledger.

The pinned Pinex C++ 1.5.0 source confirms a 1 MiB total-frame maximum including the 10-byte header. Cross-language confirmation remains pending; WORKER-009B/009C do not set this protocol limit.

**Separate WORKER-008 owner decision (2026-11-17):** Completion retained-byte admission exhaustion is CLOSED / OWNER APPROVED, OPTION A. For a valid matching Response whose full declared frame cannot reserve the Session or owner Completion byte budget, the Reader drains exactly the Body through a small fixed-size scratch buffer (no body-sized allocation). If drain succeeds and the Request has not already been terminally settled, deliver one Completion callback with no payload and a typed terminal Resource Capacity error; keep the Session open and retain its existing Request credit until callback return/cancellation. If another terminal event wins during drain, do not deliver a duplicate. If drain fails, close the Session under transport-error/Forced Close policy. Malformed or over-maximum frames do not use this path.

**Owner approval (2026-11-17):** the owner approved Option A and all four values above as official V1 defaults. Each is an independently configurable positive finite admission ceiling, applied to library-owned retained payload only. The Client's aggregate Application and Completion ledgers are shared across reconnect generations; Server ledgers cover all Sessions owned by that Server. Queue byte/count limits remain independent admission sub-limits and are not added to retained-payload bytes as if they were separate physical buffers. Queue-to-active transitions release queue-only charges while the retained-byte charge follows the same buffer. No capacity is eagerly allocated. These defaults are not WORKER-009C hard maxima and do not establish an RSS limit.

### 3.4 WORKER-009C — hard maxima and validation boundary (CLOSED / OWNER APPROVED / OPTION A, 2026-11-17)

The owner approved Option A. The values below are binding V1 configuration-validation ceilings, not recommended operating points, preallocations, or process-wide limits. They apply to the corresponding Client/Server owner or Session ledger.

| Setting | V1 default | Approved valid range / hard maximum |
|---|---:|---:|
| Application active workers per owner | CPU-derived, cap 128 | 1..512 |
| Completion active workers per owner | CPU-derived, cap 64 | 1..256 |
| OnClose active workers per owner | CPU-derived, cap 32 | 1..128 |
| Application callback concurrency per Session | 1 | 1..32 |
| Completion callback concurrency per Session | 1 | 1..32 |
| Each worker-class idle grace | 30s | 1ms..10m |
| OnClose event credits per owner | 1,024 | 1..4,096 |
| Incoming Application frames per Session | 256 | 1..1,024 |
| Outgoing Application frames per Session | 256 | 1..1,024 |
| Aggregate queued Application frames per Server | 65,536 | 1..262,144 |
| Outstanding Request credits per Session | 128 | 1..512 |
| Aggregate outstanding Request credits per owner | 32,768 | 1..131,072 |
| Retained Application bytes per Session | 16 MiB | 10 bytes..64 MiB |
| Aggregate retained Application bytes per owner | 512 MiB | 10 bytes..2 GiB |
| Retained Completion bytes per Session | 16 MiB | 10 bytes..64 MiB |
| Aggregate retained Completion bytes per owner | 256 MiB | 10 bytes..1 GiB |

**Approved validation and cross-field rules:**

1. Apply all Functional Options first, then validate the completed effective configuration as a unit.
2. Validation must finish before creating/opening any Socket, starting any Goroutine, or creating other active network/runtime resources.
3. All count and byte limits require a positive value (minimum 1), except retained-payload byte limits whose minimum is 10 bytes. Worker idle grace is valid from 1ms through 10m. The only intentional zero-valued exception across the configuration remains `EnquireLinkIdleInterval=0`, which disables automatic outgoing Enquire Link probes only.
4. Owner and per-Session limits are independent. An aggregate limit may be lower than a per-Session limit or lower than the theoretical sum of all Session capacities; admission must satisfy each applicable ledger independently. Do not reject a configuration merely because aggregate capacity is below that theoretical sum.
5. Per-Session Application/Completion concurrency is intersected with the corresponding owner/class active-worker ceiling at dispatch. Do not reject a larger Session concurrency value solely because the owner ceiling is lower.
6. Queue bytes/counts, retained-payload bytes, Request credits, OnClose event credits, and worker permits are independent accounting ledgers. Do not double-count one payload during queue-to-active transitions or sum overlapping ledgers as separate physical memory.
7. Protect all byte conversions, capacity calculations, and counter increments/decrements against integer overflow/underflow. Failed reservations must not partially mutate accounting.
8. All owner ceilings are scoped to one Client or Server instance, not process-wide. Client reconnect generations share that Client's owner ledgers; separate Client/Server instances retain independent budgets.
9. The 10-byte retained-byte minimum covers only a header-sized frame. It does not guarantee admission of larger valid frames; existing directional overload and bounded Completion-drain policies remain binding.
10. WORKER-009C does not set Maximum Frame Size. PROTOCOL-001 separately source-verifies 1 MiB total Frame (header included) against pinned Pinex C++ 1.5.0; cross-language golden-frame confirmation remains pending.

**Approved Functional-Option mapping:** provide one typed, independent Functional Option per semantic setting. Owner worker ceilings, OnClose credits, owner Request credits, and owner retained-byte ceilings are scoped to their owning Client/Server; aggregate queued Application frame count is Server-only; per-Session callback concurrency and per-Session frame/Request/retained-byte limits attach to Session configuration/inheritance; worker idle grace is independently configurable per worker class. Omitted options preserve the approved defaults; each explicit option changes only its own setting. Do not introduce a generic map, mutable live config, or hot reload. Exact exported identifier spelling and final constructor/Session option placement remain API-001 public-surface work.

**Decision:** `CLOSED / OWNER APPROVED / OPTION A` (2026-11-17). Implementation remains NOT AUTHORIZED.

### 4. Defaults already approved and unchanged

| Setting | Approved default | Scope |
|---|---:|---|
| Outgoing Application queue bytes | 4 MiB | Per Session |
| Incoming Application waiting-queue bytes | 4 MiB | Per Session |
| Aggregate queued Application frame bytes | 256 MiB | Per Server, incoming + outgoing |
| Bound Sessions | 1,024 | Per Server |
| Pending pre-Bind connections | 128 | Per listener |
| Absolute pre-Bind handshake deadline | 30s | From TCP acceptance |
| Control-PDU allowance | 4 KiB | Per Session |
| Enquire Link idle interval | 30s | Explicit zero disables outgoing probes only |
| Enquire Link response timeout | 10s | Per Session |

### 5. Zero, ownership and admission rules

- Omitted Functional Options select the approved/recommended positive finite default.
- Zero is never interpreted as Unlimited for worker, queue, event, Request-credit or retained-byte limits.
- Explicit zero/negative values for required positive limits and worker idle grace are rejected. The already-approved EnquireLinkIdleInterval=0 remains the intentional disable switch.
- Per-Session concurrency and owner active-worker ceilings are independent; actual dispatch is bounded by both.
- Every count/byte limit is lazy admission capacity, not eager allocation.
- Queue bytes/counts, active-worker permits, Request credits, OnClose event credits and retained-payload bytes remain distinct ledgers. Do not sum them as if they were separate physical buffers.
- Client reconnect generations share the same Client owner budgets. Independent Client/Server instances remain isolated; no process-global cap is introduced.
- Completion-byte exhaustion must never silently discard a matching Response. The owner-approved policy is bounded Body drain with a fixed scratch buffer, followed by a terminal Resource Capacity Completion callback without Response payload; the Session stays open. A drain/transport failure closes the Session under the transport-error policy. See WORKER-008 above.

### 6. Owner decision sequence

**WORKER-009C is CLOSED / OWNER APPROVED / OPTION A.** Next architecture work is API-002, API-003 and exact Pinex C++ 1.5.0 protocol compatibility. Exact exported identifiers remain API-001 public-surface work.

**Guardrail:** design/documentation only. No Go/C++ source, tests, benchmarks, builds, dependency changes, CI, deployment or operational changes are authorized.

---



## PROTOCOL-001 — Pinex 1.5.0 source baseline and Maximum Frame Size (SOURCE VERIFIED, 2026-11-17)

**Compatibility baseline:** `majiddarvishan/pinex`, branch `develop`, exact audited HEAD `f7bd1eb779baff0d10e624f20522df345e6ee747`; `CMakeLists.txt` declares version `1.5.0`. Re-pin the branch and re-audit before any future cross-language test or implementation in case it advances.

**Maximum Frame Size:** `session.hpp` uses `detail::flat_buffer<uint8_t, 1024 * 1024>`; its receive parser rejects `command_length < 10` or `command_length > receive_buf_.capacity()`. `command_length` is the total Frame length and includes the 10-byte Header. Thus the maximum accepted inbound Frame is exactly **1,048,576 bytes total**, with at most **1,048,566 Body bytes**. The same buffer/bound applies before Bind and after Bind.

**Go compatibility requirement:** reject inbound and outbound total Frames above 1 MiB. Pinex's current `send_impl()` does not preflight the same outbound cap before serialization/queueing, but a peer running this Pinex version rejects such an oversized inbound Frame; neta-go must not emit one. This requirement preserves peer acceptance and does not change the wire layout.

**Status:** source baseline and maximum-frame fact verified; golden-frame artifacts and real Go↔C++ socket confirmation remain OPEN and must be completed only after implementation/test authorization. No test or implementation was run for this source review.


## API-002 — Lifecycle, Timeout, Reconnect and Shutdown (DESIGN IN PROGRESS, 2026-11-17)

Detailed draft: [NETA_GO_API_002_LIFECYCLE_TIMEOUT_SHUTDOWN_DESIGN_2026-11-17.md](archive/design-2026-11/NETA_GO_API_002_LIFECYCLE_TIMEOUT_SHUTDOWN_DESIGN_2026-11-17.md). API-002 preserves Q-006/Q-007, Q-010, API-001b-FC-A, N-ORD2, DONE-A, C-ORD-B and WORKER-009A..C. **API-002-01 through API-002-03 are CLOSED / OWNER APPROVED / OPTION A:** RequestTimeout=30s from successful local admission; FrameAssemblyTimeout=30s absolute from first Frame Header byte on a Bound Session, not reset by progress; ConnectTimeout=30s absolute per Client Dial attempt, including DNS and TCP establishment, with an earlier caller Context taking precedence. Each setting is independently configurable and positive-only. Pre-Bind remains 30s absolute from TCP accept. Next: API-002-04 Bind response timeout. No implementation or tests authorized.


## API-002-01 — Request deadline origin and default (CLOSED / OWNER APPROVED / OPTION A, 2026-11-17)

**Decision:** Option A — start the Request deadline immediately after successful local admission. The Go default is **30 seconds**, independently configurable for Client and Server via typed Functional Options; no per-call timeout override is included in V1. The deadline includes time spent in the bounded outbound FIFO, waiting for Writer ownership, TCP Write, and peer response. The timeout must be positive; zero does not disable it. No additional upper hard maximum has been approved.

**Admission and timeout race contract:** successful admission is the atomic reservation of Sequence, Request credit, outgoing queue frame/byte capacity and retained-payload capacity plus insertion into the bounded FIFO. If timeout wins before Writer claim, cancel the queued frame so it cannot be sent and release queue and queued-payload charges exactly once. The accepted Request still produces exactly one timeout Completion; Request credit and Sequence protection remain until Completion callback return or permitted cancellation under PERF-003. If Writer claim wins first, the library cannot revoke send ownership or promise that no bytes will be transmitted; Writer-owned memory remains accounted until Write completion or transport teardown. A late Response cannot resurrect the timed-out Request. Timeout alone does not close the Session. Timeout/Response/Close races have exactly one terminal-settlement winner.

**Alternatives not selected:** B (start after full TCP Write) and C (mandatory per-call timeout with no owner default).

**References:** [API-002 lifecycle design](archive/design-2026-11/NETA_GO_API_002_LIFECYCLE_TIMEOUT_SHUTDOWN_DESIGN_2026-11-17.md) §5; API-004 configuration contract §11.4.

**API-002-02 is now CLOSED / OWNER APPROVED / OPTION A:** 30s absolute Frame Assembly Timeout from the first byte of each Frame Header on a Bound Session, never reset by progress; expiry closes only the affected Session and releases partial reservations exactly once. **Next:** API-002-03 TCP Connect Timeout; proposed 30s absolute per Dial attempt. Implementation remains NOT AUTHORIZED.


## API-002-02 — Frame Assembly Timeout (CLOSED / OWNER APPROVED / OPTION A, 2026-11-17)

**Decision:** Option A — **30-second absolute deadline** for every inbound Frame on a Bound Session, starting when the Reader first observes the first byte of that Frame's Header. The deadline covers the remaining Header and the complete declared Body; progress does not reset it. On expiry, close only the affected Session under the existing terminal/Forced Close path; never skip bytes or attempt stream resynchronization. Other Sessions remain unaffected.

**Configuration:** independently configurable on Client and Server via typed Functional Options; accepted Server Sessions inherit the Server value. The setting is positive-only; explicit zero is invalid. No additional upper hard maximum was approved. This Go policy does not change Pinex wire compatibility; Pinex C++ 1.5.0 has no equivalent bound-session frame-assembly deadline.

**Resource behavior:** do not allocate Body storage before complete Header validation and admission. WORKER-008's declared full-frame reservation remains held during partial Body assembly and is released exactly once on timeout; partial Header state releases only its bounded parser storage. A Completion-budget-failure Body drain uses the same original Frame Assembly deadline; if it expires, close the Session and do not emit a Resource Capacity Completion. No callback is invoked for an incomplete Frame. The independent absolute Pre-Bind handshake deadline remains 30s from TCP acceptance and is not extended by Frame progress.

**Future acceptance criteria (not run):** fragmented/slow-trickle Header and Body; no deadline reset on progress; exact-boundary completion race; partial reservation release exactly once; Completion scratch-drain expiry; Session isolation; no callback/Request resurrection.

**References:** API-002 lifecycle design §5.1; API-004 configuration contract §11.5; WORKER-008; Resource Admission Design §10.

**Next:** API-002-03 — TCP Connect Timeout. Proposal: 30s absolute deadline per Dial attempt. Implementation remains NOT AUTHORIZED.


## API-002-03 — TCP Connect Timeout (CLOSED / OWNER APPROVED / OPTION A, 2026-11-17)

**Decision:** Option A — a **30-second absolute deadline** for each Client TCP Dial attempt, starting immediately before Dial and covering DNS/name resolution plus TCP establishment. Use a context-aware Dial path so DNS is not performed outside the deadline.

The caller's Context cancellation always applies; an earlier caller deadline takes precedence over the internal ConnectTimeout. If ConnectTimeout wins, terminate only that attempt: no Session is created/published, no Bind is sent, and no Session Reader/Writer or callback worker starts. A socket returned concurrently after timeout has won must be closed. If TCP establishment wins, the independent Bind response deadline begins in the next phase; ConnectTimeout does not carry over. The setting is Client-only, independently configurable through a typed Functional Option, positive-only (zero invalid), and has no additional approved hard maximum. This decision does not enable AutoReconnect or authorize retries.

**References:** API-002 lifecycle design §5.2; API-004 configuration contract §11.6.

**Next:** API-002-04 — Bind response timeout. Proposal: 30s absolute from TCP establishment, before sending Bind, covering Bind Write and response wait. Implementation remains NOT AUTHORIZED.


## Architecture Freeze decision register issued (OPEN, 2026-11-17)

The consolidated owner-choice set is recorded in [NETA_GO_ARCHITECTURE_FREEZE_DECISION_REGISTER_2026-11-17.md](archive/design-2026-11/NETA_GO_ARCHITECTURE_FREEZE_DECISION_REGISTER_2026-11-17.md). It covers API-002-04..08, API-001 final public surface, API-003 module/package architecture and PROTOCOL-001 Go adoption of the source-verified 1 MiB total-frame ceiling. This entry does not approve any option. Existing approvals, including API-002-01..03 and WORKER-001..009C, remain unchanged. Implementation and tests remain NOT AUTHORIZED.

## Final Architecture Freeze owner approvals (2026-11-17)

**Owner response:** «گزینه‌های A» — approved Option A for every remaining item in the consolidated Architecture Freeze Decision Register.

- **API-002-04 — CLOSED / OWNER APPROVED / OPTION A:** BindResponseTimeout=30s absolute from TCP establishment before Bind Write; covers Bind Write and matching response. Earlier caller Context wins; timeout closes unbound transport. Bind timeout/rejection non-retryable.
- **API-002-05 — CLOSED / OWNER APPROVED / OPTION A:** UnbindTimeout=10s absolute from Unbinding; includes admission closure, accepted Application FIFO drain, Unbind Write and matching response. Timeout/earlier Context escalates to Forced Close A; terminal cause ErrUnbindTimeout.
- **API-002-06 — CLOSED / OWNER APPROVED / OPTION A:** WriteTimeout=30s absolute per Frame from Writer ownership; Application and Control Frames; progress does not reset; queue wait excluded; expiry closes the affected Session.
- **API-002-07 — CLOSED / OWNER APPROVED / OPTION A:** AutoReconnect=false by default; explicit opt-in. Retry transient Dial failure/timeout and unexpected transport loss after Bound only. Bind rejection/timeout non-retryable. Single reconnect supervisor; exponential Full Jitter, 1s base window, 30s cap, reset after 30s continuously Bound. No Request replay/resend; Stop permanently disables reconnect.
- **API-002-08 — CLOSED / OWNER APPROVED / OPTION A:** Graceful Unbind then Forced Close escalation; terminal/idempotent Client/Server Stop; Server closes Listener and Pre-Bind connections first, then starts Bound Session Unbinds concurrently. Context expiry forces remaining Sessions closed and waits for Done. Stop/Done never join callbacks; started callbacks retain worker/Request/retained-byte credits until return.
- **API-001 — CLOSED / OWNER APPROVED / OPTION A:** Minimal root-package callback-first API; NewClient/NewServer; Client Connect/CurrentSession/Stop; Server Start/Addr/Stop; Session SendRequest/SendNoWait/SendResponse/Unbind/Close/Done/Err/State/SystemID/RemoteAddr. Construction-time handler registration only; Session.Err() exposes terminal cause after Done.
- **API-003 — CLOSED / OWNER APPROVED / OPTION A:** module github.com/majiddarvishan/neta-go; sole public root package neta; one initial internal pure-Go package internal/wire; runtime remains unexported in root files; no public client/server/session/protocol subpackages.
- **PROTOCOL-001 — CLOSED / OWNER APPROVED / OPTION A:** fixed 1,048,576-byte total Frame in both directions, including 10-byte Header; maximum Body 1,048,566 bytes. Inbound oversized Frames rejected before Body allocation and close offending Session/Pre-Bind transport. Outbound oversized Frames rejected before Sequence/Pending/Queue admission with ErrFrameTooLarge.

**Result:** all eight remaining owner decisions are CLOSED / OWNER APPROVED / OPTION A. Together with API-002-01..03, API-001a/b, API-003, API-004, PERF-002/003 and WORKER-001..009C, no fundamental owner architecture decision remains open. Golden frames, cross-language verification, tests, benchmarks and PERF-004 remain implementation/evidence tasks. Implementation remains NOT AUTHORIZED.


## Implementation Authorization — Phase 1 only (2026-11-17)

The owner explicitly authorized Phase 1 implementation in this conversation («آره، اجازه داری»). This supersedes earlier blanket NOT AUTHORIZED statements only for the scope below.

**Scope:** approved module skeleton/root package, typed Functional Options, immutable effective configuration, approved defaults, apply-all-then-validate behavior, API-004/WORKER-009C validation and checked arithmetic, API-001 configuration errors/state declarations, focused tests and CI.

**Baseline at authorization:** main HEAD f3f525e5f36f65235a4c8e023cfafb4bfd6b5737. The authorization is also recorded in HANDOFF.md and IMPLEMENTATION_AUTHORIZATION_2026-11-17.md.

**Boundary:** Phase 2 Wire Protocol and all later runtime/transport/worker/reconnect/interoperability/benchmark/release/deployment work remain NOT AUTHORIZED and require separate owner approval. No frozen architecture decision is reopened.


## Phase 2 Authorization — Wire Protocol (2026-11-17)

The owner explicitly approved beginning Phase 2 by replying «ادامه بده» after being asked whether Phase 2 (Wire Protocol) was authorized. This approval is scoped to protocol implementation only.

**Authorized scope:** pure-Go `internal/wire` package; Pinex 1.5.0 10-byte frame header and Big Endian fields; frame encode/decode and size validation; Bind Request/Response with bind_type and C-octet system_id; Stream Request/Response raw body; Unbind and Enquire Link control PDUs; sequence fields/semantics; unit and golden-vector tests; documentation and CI.

**Compatibility reference:** Pinex C++ develop HEAD `f7bd1eb779baff0d10e624f20522df345e6ee747`, version 1.5.0. Re-pin/re-audit if the develop branch moves before interoperability testing.

**Hard protocol maximum:** 1,048,576 bytes total including the 10-byte header; maximum Body 1,048,566 bytes. The limit is fixed, not configurable, and applies inbound and outbound.

**Not authorized:** TCP transport/read-write loops, Client/Server runtime integration, lifecycle/shutdown/reconnect, worker scheduler, resource-admission runtime, cross-language socket test harness requiring C++ execution, benchmarks, release or deployment. Those belong to later phases and require separate owner approval.

No frozen architecture decision is reopened. Phase 1 remains complete with CI PASS. Phase 2 implementation must not import root package `neta` from `internal/wire`; the package uses only the Go standard library.


## Phase 2 — Wire Protocol implementation authorization (2026-11-17)

Owner approval was explicitly granted in this conversation by replying «ادامه بده» to the question asking permission to start Phase 2. This approval supersedes the earlier Phase-2-not-authorized wording, only for the scope below.

**Scope:** pure-Go `internal/wire`; Pinex 1.5.0 frame Header and complete Frame codec; Bind Request/Response; raw Stream Request/Response; empty Unbind and Enquire Link Request/Response; per-Session nonzero Sequence generator; fixed 1 MiB total frame bound; focused golden/boundary/concurrency tests.

**Compatibility source:** Pinex develop HEAD `f7bd1eb779baff0d10e624f20522df345e6ee747`, version 1.5.0. Wire fields are BE u32 length, u8 command, u8 status, BE u32 sequence; Bind body is u8 bind_type followed by NUL-terminated system_id (maximum 19 bytes); Stream body is raw bytes.

**Out of scope / not authorized:** TCP transport, read/write loops, Client/Server runtime integration, Session lifecycle, worker scheduling, resource admission runtime, reconnect, socket-level cross-language test execution, benchmarks, release and deployment. Those require later phase authorization.

Implementation must stay inside `internal/wire`, use only the standard library, and must not import root package `neta`. Root `neta` may depend on `internal/wire`.



## Phase 2 implementation evidence — 2026-11-17

**Phase 2 Wire Codec: COMPLETE** within the explicitly owner-authorized scope.

- Verified implementation commit and code/test baseline: `b026dadd9ad0b33118b05f49477e1412a4255978`.
- Go CI run `44044273742`: PASS — gofmt, go vet, go test, go test -race.
- C++ compatibility CI run `44044273818`: PASS — compile pinned C++ PDU serializer snapshot, regenerate/diff golden frames, run Go golden tests.
- Pinned Pinex source: version 1.5.0, commit `f7bd1eb779baff0d10e624f20522df345e6ee747`.
- Corrected Pinex's omitted/empty Bind Response Body semantics; Go now returns default `bi_direction` and empty system ID.
- Source snapshot provenance and original Git blob hashes: `testdata/pinex-1.5.0/source/SNAPSHOT.md`.

The C++ fixture generator uses actual production PDU serializer templates; its Header writer mirrors the audited private `session::serialize_header` implementation. The private Pinex repo cannot be checked out by neta-go Actions without a cross-repository credential, so the exact pinned source headers are snapshotted in this repo. This is compiled C++ golden compatibility, not live TCP/socket interoperability.

**Not authorized:** Phase 3 TCP transport/read/write loops, runtime integration, Session lifecycle, worker scheduler, resource admission runtime, reconnect, live socket interoperability, benchmarks, release and deployment. Obtain separate owner authorization before starting Phase 3.

## 49. Phase 2 Wire Codec — implementation and C++ golden compatibility COMPLETE (2026-11-17)

**Owner authorization:** Phase 2 was explicitly approved by the owner with «ادامه بده». Scope remains pure-Go `internal/wire`, Pinex 1.5.0 framing/PDU codecs, fixed 1 MiB frame cap, Sequence semantics, unit/golden tests, docs and CI.

**Implementation result:** COMPLETE within that scope.

- Go package: `internal/wire`; standard library only; no dependency on root `neta`.
- Pinex source baseline: `majiddarvishan/pinex`, develop HEAD `f7bd1eb779baff0d10e624f20522df345e6ee747`, CMake version 1.5.0.
- Frame: 10-byte header, BE u32 total length, u8 command, u8 status, BE u32 sequence; fixed 1,048,576-byte total maximum.
- PDU: Bind Request/Response, raw Stream Request/Response, header-only Unbind and Enquire Link Request/Response.
- Sequence: starts at 1, increments, skips zero on uint32 wraparound.
- Compatibility correction: Pinex `bind_response` has `can_be_omitted=true`; an empty Body decodes to default `bi_direction` and empty system ID. Go now matches this.
- Go deliberately rejects malformed Bind encodings (invalid bind_type, missing terminator, embedded NUL/trailing bytes) and nonempty control bodies; this is stricter than legacy C++ deserialization for malformed input only. Valid wire encodings match.

**C++ fixture evidence:** `testdata/pinex-1.5.0/` contains a verbatim, narrowly scoped snapshot of 12 production headers with upstream blob SHA values recorded in `source/SNAPSHOT.md`. The fixture generator calls the actual Pinex 1.5.0 `serialize_to` and `deserialize` PDU templates. Its 10-byte header writer mirrors `session::serialize_header` at the pinned source commit. The private Pinex repository cannot be checked out by neta-go's GitHub Actions runner without a cross-repository credential, so CI compiles the exact pinned source snapshot instead. This is a compiled C++ serializer golden check, not a live socket-level integration test.

**Verification at current implementation revision:**

- Current verified main HEAD: `b026dadd9ad0b33118b05f49477e1412a4255978`.
- Go CI run `44044273742`: PASS — gofmt, go vet, go test, go test -race.
- C++ compatibility CI run `44044273818`: PASS — compile pinned C++ serializer fixture generator, regenerate and diff all golden frames, run Go golden compatibility tests.
- Golden vectors cover Bind Request/Response, empty Bind Response, Stream Request/Response, Unbind Request/Response and Enquire Link Request/Response.

**Explicit exclusions:** no TCP transport, socket read/write loops, Client/Server runtime integration, Session lifecycle, worker scheduler, resource admission runtime, reconnect, live Go↔C++ socket test, benchmarks, release or deployment. These remain Phase 3+ work and require separate owner authorization.


## 50. Phase 3 Session Transport & Lifecycle — implementation COMPLETE (2026-11-17)

**Owner authorization:** Phase 3 was explicitly approved in chat pg_07. This entry records implementation evidence only; it does not authorize Phase 4 or later.

**Result:** COMPLETE / CI PASS at `cc0d25e9252b48f38dcddeeb53eaa6e7fe1cbf4c`.

- One Reader, one serialized Writer and one bounded Session control/deadline loop.
- Session-side Bind/Pre-Bind, absolute Frame Assembly and Writer deadlines, idle-only Enquire Link, Request tracking/correlation, Graceful Unbind and Forced Close A.
- Done closes after internal teardown and terminal-cause publication; it does not wait for user callbacks.
- Regression hardening: outbound activity cancels a queued Enquire Link; pre-Writer-claim Responses cannot settle queued Requests; the first post-Bind server Frame retains its absolute assembly deadline; RequestTimeout starts after successful FIFO admission; Unbind Context cancellation exposes the approved ErrUnbindTimeout terminal classification.
- `session_test.go` contains 33 focused tests.

**Verification:**
- Go Actions run `44057820360`: PASS — gofmt, go vet ./..., go test ./..., go test -race ./....
- Pinex Wire Compatibility run `44057820405`: PASS — pinned C++ 1.5.0 production serializer fixture build, golden comparison and Go wire tests.

**Strict boundary:** Phase 4 full resource admission/owner ledgers, Phase 5 bounded worker scheduler, Phase 6 Client/Server orchestration/reconnect, Phase 7 live TCP interoperability/fault-injection, Phase 8 performance and Phase 9 release remain outside Phase 3 and are not authorized by this entry. No architecture, public API or wire contract was reopened.


## 51. Phase 4 Resource Admission & Accounting — implementation COMPLETE (2026-11-17)

This entry records implementation of previously owner-approved resource policies; it does not introduce or reopen a design decision.

**Result:** COMPLETE / CI PASS at source HEAD `2935402366603267ba60c181a057d26cf0e7e9a6`.

- Independent Client/Server owner ledgers: Request credits, retained Application/Completion bytes, OnClose event credits; Server aggregate incoming+outgoing Application queue bytes/frames.
- Per-Session outgoing/incoming queue bytes/counts and retained payload bytes.
- Outgoing reserve-before-copy and Request-credit admission; no Sequence/Pending publication on rejected capacity.
- Incoming Header reservation before Body allocation; incoming overload closes only the offending Session.
- Matched Completion reserve-before-allocation; capacity exhaustion drains using a fixed 4 KiB scratch buffer under the original absolute Frame Assembly deadline, then reports no-payload `ErrCapacity` Completion if the Request remains live.
- Queue-only Application charges release at callback start; retained payload charges follow callback ownership through callback return even after Session.Done.
- OnClose owner credits are best-effort, skipped at capacity and released on callback return/cancellation.
- Partial read, scratch-drain timeout, Forced Close A, queued callback cancellation, owner isolation, exact boundary, concurrent admission and race tests.
- `session_test.go`: 46 tests; `resource_ledger_test.go`: 8 tests.

**Verification:**
- Go Actions `44062568415`: PASS — gofmt, go vet ./..., go test ./..., go test -race ./....
- Pinex Wire Compatibility `44062568425`: PASS — pinned C++ 1.5.0 golden-frame workflow.

**Strict boundary:** Phase 5 physical Worker Scheduler, Phase 6 Client/Server orchestration/reconnect, Phase 7 live TCP interoperability/fault-injection campaign, Phase 8 performance and Phase 9 release remain outside this authorization. No public API, wire contract, default or resource limit was changed.


## 52. Phase 5 Bounded callback Worker Scheduler — implementation COMPLETE (2026-11-17)

This entry records implementation of frozen WORKER-001..009C contracts; it does not add or reopen an architecture decision.

**Result:** COMPLETE / CI PASS at source HEAD `c72136693f85e61239bfca42bd04b40e66eddc27`.

- Client and Server each own an independent dispatcher containing three physically isolated lazy pools: Application, Completion and OnClose.
- Owner/class worker ceilings and per-Session concurrency are enforced; the same owner dispatcher is designed to be reused across Client generations and all Server Sessions.
- Per-class round-robin ready-Session scheduling uses one reusable ready node per Session/class and preserves per-Session FIFO callback selection.
- Worker goroutine creation is lazy and bounded by the owner/class ceiling; idle workers are reused during the approved grace and retire to a zero warm-idle floor. Running callbacks are never retired.
- Session.dispatchMu establishes the single callback-start / Forced Close A cancellation boundary. Queued Application/Completion callbacks cancel once; started callbacks retain active capacity and existing Request/payload charges until return.
- OnClose remains eligible only after Done, uses the existing bounded owner event credit and is permanently skipped when queued + running event credits reach the owner limit.
- No user callback runs under a Session or pool lock; the internal Reader/Writer/control engine does not wait for callback completion.

**Verification:** 16 Worker Scheduler tests; 46 Session/transport tests; 8 owner-ledger tests. Go CI `44066876353` PASS (gofmt, vet, unit, race). Pinex Wire Compatibility `44066876291` PASS (golden frames only).

**Strict boundary:** Client Dial/Server Listen/accept and Session-generation/reconnect orchestration remain Phase 6; live Go↔Pinex TCP interoperability remains Phase 7; performance benchmarks/pooling remain Phase 8; examples/release/deployment remain Phase 9. No public API, default, wire contract or approved design decision changed.


## 53. Phase 6 Client/Server Orchestration — implementation authorization (2026-11-17)

The owner explicitly authorized Phase 6 by replying «ادامه بده» after the Phase 6 authorization question. This authorizes implementation of P6-01..P6-11 in `.codex/TASKS.md`, strictly under the already-closed API-001 and API-002 contracts. It does not reopen architecture decisions.

**Authorized:** Client Connect/Bind, lifecycle, CurrentSession, reconnect supervisor and generation fencing; Server Listen/Accept, bounded Pre-Bind and Bound admission, BindValidator, duplicate System ID registry, terminal graceful-to-forced Stop; shared owner resource/worker ledgers; focused tests and CI.

**Not authorized:** Phase 7 live Go↔Pinex TCP interoperability/fault-injection campaign, Phase 8 performance benchmark/optimization, Phase 9 examples/release/deployment.

**Known contract gap to clarify before Client Bind implementation:** current frozen ClientOption/config surface contains no SystemID or BindType input, although Client.Connect is specified to send Bind. No default or public option is inferred by this authorization. Server-side work may proceed independently.


## 54. Phase 6 Server lifecycle/admission implementation progress — 2026-11-17

This entry records implementation evidence for the owner-authorized Phase 6 Server slice. It does not add or reopen an architecture/API decision.

**Result:** P6-04..P6-08 COMPLETE / CI PASS at source HEAD `8eead509c6817722d6b7c6f5e5a17e1734749911`.

- Server Start/Addr/Accept, listener-first Stop and terminal/idempotent lifecycle.
- Pre-Bind socket admission slot reserved before Session allocation; default cap 128; absolute accept-to-Bind deadline.
- MaxBoundSessions capacity reservations; optional BindValidator; duplicate SystemID rejection with Pinex-compatible failed Bind Response; no eviction.
- SystemID registry promotion only after Bind Response Write; pointer-identity cleanup; release pending reservations even if close wins before Session.SystemID publication.
- Server-owned resource ledger and callback dispatcher shared across all accepted Sessions.
- Server Stop closes Listener, closes Pre-Bind Sessions, concurrently Graceful-Unbinds Bound Sessions and forces remaining Sessions on caller Context expiry; it waits for internal Done, not callbacks.
- 11 focused tests in `server_lifecycle_test.go`.

**Verification:**
- Go Actions [44070940615](https://github.com/majiddarvishan/neta-go/actions/runs/44070940615): PASS — gofmt, go vet ./..., go test ./..., go test -race ./....
- Pinex Wire Compatibility [44070940706](https://github.com/majiddarvishan/neta-go/actions/runs/44070940706): PASS.

**Remaining Phase 6:** Client Connect/Bind, CurrentSession, Client Stop, reconnect supervisor, generation fencing and Client lifecycle tests. The frozen ClientOption/clientConfig has no SystemID or BindType input; no default is approved. Ask the owner before adding that public configuration.


## 55. Phase 6 Client CurrentSession/Stop lifecycle implementation progress — 2026-11-17

This entry records implementation evidence within the owner-authorized Phase 6 scope; it does not add a new API decision.

**Result:** Client CurrentSession/Stop sub-scope COMPLETE / CI PASS at source HEAD `a05a735aa0383d2588b41b1a2258282d734ff72b`.

- `Client.CurrentSession() (*Session, bool)` returns only the current Bound generation and hides disconnected/stopped states.
- `Client.Stop(ctx)` is terminal/idempotent, cancels active Connect/reconnect contexts when present, Gracefully Unbinds Bound Sessions, forces on Context expiry and waits for internal Done only.
- Concurrent/repeated Stop shares one terminal shutdown; no second Unbind is issued.
- 4 focused tests in `client_lifecycle_test.go`.

**Verification:**
- Go Actions [44071959633](https://github.com/majiddarvishan/neta-go/actions/runs/44071959633): PASS — gofmt, vet, unit and race.
- Pinex Wire Compatibility [44071959704](https://github.com/majiddarvishan/neta-go/actions/runs/44071959704): PASS.

Client Connect/Bind and reconnect remain pending the missing Client SystemID/BindType input decision.


## 56. Client Bind identity API — OPTION B APPROVED (2026-11-17)

The owner selected **Option B** for the missing Client Bind identity input before Client Connect implementation.

- **WithClientSystemID(string)** is mandatory for NewClient; the value must be non-empty, contain no NUL byte, and fit the Pinex 1.5.0 system_id wire field (at most 19 bytes before its terminator).
- **WithClientBindType(BindType)** is optional. The default is **BindTypeBiDirectional**; callers may explicitly select **BindTypeUniDirectional**.
- The public BindType constants are BindTypeUniDirectional and BindTypeBiDirectional.
- **Client.Connect(ctx)** keeps its frozen signature and performs TCP Dial followed by Bind.
- Uni-directional Client semantics are requester-only: the Client may send Stream Requests, drains/ignores incoming peer Requests, and rejects SendResponse with ErrProtocol. This matches the pinned Pinex C++ 1.5.0 high-level Client behavior.
- No wire format or API-001/API-002 decision is reopened. The existing Client owner resource ledger and callback dispatcher are shared across all Session generations.

This decision unblocks the remaining owner-authorized Phase 6 Client Connect/Bind and reconnect implementation. Phase 7 live TCP interoperability, Phase 8 performance work and Phase 9 release work remain separately gated.


## 57. Phase 6 Client Connect/Bind and reconnect — implementation evidence (2026-11-17)

**Status:** COMPLETE / CI PASS  
**Verified source HEAD:** f8ce7669d2bbde33d3134d300e3256ae290dc529  
**Implementation report:** NETA_GO_PHASE_6_CLIENT_CONNECT_IMPLEMENTATION_2026-11-17.md

The Option B decision in §56 is implemented:
- mandatory SystemID and optional BindType configuration, bi-directional default;
- TCP Dial + Bind with separate absolute ConnectTimeout and BindResponseTimeout;
- caller Context precedence, including a regression guard that a completed Bind wins over later Context cancellation;
- monotonic Client Session generations and Bound-only CurrentSession publication;
- Client-owned resource ledger and callback dispatcher reused across generations;
- one opt-in reconnect supervisor with approved exponential Full Jitter (1s base, 30s cap, reset after 30s continuously Bound);
- retry only transient Dial failures/timeouts and unexpected post-Bound transport failures; Bind rejection/timeout are non-retryable; no Request replay;
- Pinex-compatible uni-directional requester-only Client semantics.

**Verification:**
- Go CI [44078517718](https://github.com/majiddarvishan/neta-go/actions/runs/44078517718): PASS — gofmt, go vet ./..., go test ./..., go test -race ./....
- Pinex Wire Compatibility [44078517770](https://github.com/majiddarvishan/neta-go/actions/runs/44078517770): PASS — pinned C++ 1.5.0 golden fixtures.

Phase 6 P6-01..P6-11 is COMPLETE. The existing Worker Scheduler race-test assertion was also hardened to wait for deferred resource release after callback return. Phase 7 live TCP interoperability, Phase 8 performance and Phase 9 release remain separately gated and NOT AUTHORIZED.


## 58. Phase 7 implementation authorization and verification boundary — 2026-11-17

The owner explicitly authorized Phase 7 — Live Interoperability and Fault-Injection Verification, covering P7-01..P7-08 in the `.codex/TASKS.md`.

The authorization permits building real-socket interoperability tests against the pinned Pinex C++ 1.5.0 Client/Server, bounded wire fuzzing, TCP/admission/callback fault injection, reconnect soak testing, CI and documentation/evidence updates.

The authorization does not reopen any frozen architecture, public API, Wire Protocol, timeout, reconnect, resource-ceiling or default decision. Phase 8 performance/optimization and Phase 9 examples/release/deployment remain separately gated and are not authorized.

**P7-01 audit result:** Pinex develop was rechecked on 2026-11-17. Its version remains 1.5.0 and its exact HEAD is f7bd1eb779baff0d10e624f20522df345e6ee747, identical to the pinned compatibility Snapshot. No source drift was found.

**Initial implementation evidence:** neta-go source HEAD be2511ba9701313526fdc03e27e8e51583f4af21; Go CI [44079860986](https://github.com/majiddarvishan/neta-go/actions/runs/44079860986) PASS; Pinex Golden Compatibility [44079861215](https://github.com/majiddarvishan/neta-go/actions/runs/44079861215) PASS. These runs do not by themselves prove live Go↔C++ socket interoperability. The dedicated Pinex test-branch workflow [44080043667](https://github.com/majiddarvishan/pinex/actions/runs/44080043667) is the live verification gate.


## 59. Phase 7 completion evidence — 2026-11-17

**Status:** COMPLETE / CI PASS  
**Final source HEAD:** 209c24a7dbc5a5aa3db95ec63705915406acacb6

The owner-authorized Phase 7 scope P7-01..P7-08 is complete. Pinex develop remains version 1.5.0 at the frozen exact SHA f7bd1eb779baff0d10e624f20522df345e6ee747.

**Verification:**
- Dedicated Pinex real-socket workflow [44081220680](https://github.com/majiddarvishan/pinex/actions/runs/44081220680): PASS — actual C++ high-level Client/Server peer, both Go↔C++ TCP directions, race/fault tests, 30-second three-Client reconnect soak and five fuzz campaigns.
- Fuzz campaigns: 1,810,074 aggregate executions across five targets (10 seconds each); no crash or failing input.
- Go CI [44081197715](https://github.com/majiddarvishan/neta-go/actions/runs/44081197715): PASS — formatting, vet, unit and race.
- Pinex Golden Compatibility [44081197688](https://github.com/majiddarvishan/neta-go/actions/runs/44081197688): PASS.

The transport blackhole case is an accepted TCP socket that withholds the Bind Response. Privileged firewall-level SYN-drop/network-namespace injection was not run. This limitation is explicitly recorded; no host firewall or production network was modified.

No frozen public API, Wire Protocol, defaults, timeout/reconnect policy, resource ceilings or architecture decision was changed. Phase 8 performance/optimization and Phase 9 examples/release/deployment remain separately gated and NOT AUTHORIZED.


## 60. Phase 8 — Performance baseline and evidence-driven optimization authorization (2026-11-17)

The owner explicitly approved the complete Phase 8 scope by replying «ادامه بده» after the direct approval question.

Authorized:
- reproducible benchmarks across codec, Request/Response, SendNoWait, payload sizes, Session scaling, producer contention, callback concurrency and bounded saturation;
- collection of throughput, p50/p95/p99, allocations/bytes, CPU, heap/GC, goroutines, RSS and contention;
- CPU, heap, mutex and block profiling;
- evidence-driven evaluation of PERF-004 allocation/pooling/batching candidates;
- correctness, race, golden and real TCP regression gates after accepted optimizations;
- recording results and task completion in the repository.

Binding limits:
- PERF-002 A remains unchanged: accepted outbound payload is snapshotted; inbound payload is owned and may be retained; user-visible inbound memory is never pooled/recycled.
- Preserve all frozen public API, Wire Protocol, timeout/reconnect, worker, queue, Request-credit, retained-byte, resource-accounting and callback-order contracts.
- No numeric performance SLA is assumed; thresholds may only be proposed after reproducible measurements and workload review.
- Race-instrumented runs are for correctness only and must not be compared as production throughput.
- Phase 9 examples/release/deployment remains unauthorized.

This approval authorizes Phase 8 implementation and benchmark execution only. It does not reopen architecture or API decisions.


## 61. Phase 9 — Documentation, examples and V1 release readiness authorization (2026-11-17)

**Decision:** Phase 9 is OWNER AUTHORIZED / IN PROGRESS. The owner approved the presented execution plan by replying «ادامه بده» on 2026-11-17.

### Authorized scope

- **P9-00:** reconcile stale phase/HEAD status in the tracker and current project entry points; refine task acceptance criteria and dependencies; record the authorization and release boundary.
- **P9-01:** build a runnable Client example using only the frozen public API.
- **P9-02:** build a runnable Server example using only the frozen public API.
- **P9-03:** complete GoDoc and user-facing documentation for Public API, options/configuration, payload ownership, callback behavior, admission/errors, timeout/reconnect, lifecycle/shutdown and Quick Start.
- **P9-04:** document Pinex 1.5.0 version/source compatibility, golden vectors, real bidirectional TCP evidence and known verification limitations.
- **P9-05:** perform test/CI coverage and release-readiness review; record supported Go/platform baseline, versioning and changelog/release notes.

### Explicit boundary

- **P9-06 release tagging is NOT authorized by this decision.** A V1 tag/release requires all P9-05 gates to pass and a separate explicit owner approval immediately before the release operation.
- No production public API signature, wire format, Pinex compatibility target, configuration default/range, timeout/reconnect behavior, callback ordering, worker topology, payload ownership, resource-accounting policy or resource ceiling is reopened.
- Examples may add code under `examples/`; documentation and CI/test harness changes are in scope. Changes to production package behavior are not in scope without a separate technical review and owner approval.
- No new third-party dependency is approved by this authorization.

### Baseline

- Repository HEAD at authorization: `d40467e44ef0535ba0a5ef83c9c5ce4a9109d9a5`.
- Production source HEAD: `209c24a7dbc5a5aa3db95ec63705915406acacb6`.
- Go correctness CI [44108072039](https://github.com/majiddarvishan/neta-go/actions/runs/44108072039): PASS.
- Pinex Wire Compatibility CI [44108072167](https://github.com/majiddarvishan/neta-go/actions/runs/44108072167): PASS.
- Phase 8 performance run [44105272003](https://github.com/majiddarvishan/neta-go/actions/runs/44105272003): PASS; PERF-004 = NO CHANGE.

The canonical execution checklist is `.codex/TASKS.md`; scope, estimates, dependencies, acceptance criteria and open release questions are in `NETA_GO_PHASE_9_RELEASE_READINESS_PLAN_2026-11-17.md`.


## 62. P9-05 — Go minimum and verified-platform support decision (2026-11-17)

**Owner approved the explicit proposal by replying «آره».** The V1 support baseline is minimum **Go 1.23**, consistent with `go.mod` and Go CI; and **Linux/amd64 on Ubuntu 24.04** as the continuously CI-verified platform. The owner's reported successful local `make verify` using Go 1.27.0 is additional verification, not a claim about an unrecorded GOOS/GOARCH.

Evidence on prior HEAD `22af702cfedb1d92848a5483194459caad15f407`: Go correctness, coverage and paired-example smoke [44119456370](https://github.com/majiddarvishan/neta-go/actions/runs/44119456370) PASS; Pinex Wire Compatibility [44119455809](https://github.com/majiddarvishan/neta-go/actions/runs/44119455809) PASS. Other operating systems and architectures remain unverified and must not be described as officially supported.

**Boundary:** only the P9-05 support baseline subtask is approved. Overall P9-05 remains open pending exact LICENSE holder/year, version/changelog review, and branch protection/release-settings verification. P9-06 release tagging and GitHub Release are not authorized; no frozen public API, wire protocol, defaults, worker limits or production behavior changes are approved by this decision.


## 63. P9-05 — Copyright holder, year and commercial license policy (2026-11-17)

**Owner decision:** Copyright holder is **Majid Darvishan** and copyright year is **2026**. The owner explicitly has no objection to others using neta-go commercially.

- Preserve the repository's existing **Apache License 2.0**. It is a permissive license allowing commercial and proprietary use, reproduction, modification and distribution under its terms. No new non-commercial restriction or license switch is required or approved.
- Replace the placeholder copyright notice in the LICENSE appendix with `Copyright 2026 Majid Darvishan` while preserving the full Apache-2.0 legal terms.
- README must accurately state that commercial use is permitted **subject to the license's conditions**, including retaining applicable copyright/license notices and satisfying required notices for redistribution.
- Mark the copyright/licensing checkbox complete in `.codex/TASKS.md` and `docs/RELEASE_READINESS.md`.

**Boundary:** This is a copyright/license attribution decision within P9-05. It does not approve a version, release notes, V1 tag, GitHub Release or any production API/wire/default behavior change. Branch protection and version/changelog review remain open.


## 64. P9-05 — Semantic version and changelog acceptance for V1 (2026-11-17)

**Owner approved:** intended first-release semantic version **`v1.0.0`** and the present entries in `CHANGELOG.md` (currently headed **Unreleased**) by replying «آره» to the explicit approval request.

- This is approval of the **version designation and proposed release notes**, not approval to create a V1 tag, modify release history, publish a GitHub Release or treat an unreleased version as available.
- Preserve the existing Unreleased changelog content unchanged at this stage. Only under a separate P9-06 publication authorization should the release record be finalized.
- Go correctness / paired-example / race CI [44159858260](https://github.com/majiddarvishan/neta-go/actions/runs/44159858260) and Pinex Wire Compatibility [44159858233](https://github.com/majiddarvishan/neta-go/actions/runs/44159858233) passed on pre-decision HEAD `11d2a0a9508b59e603f038e14772d29bb1bb17ea`.
- Repository `main` branch metadata reports `protected=false`, repository rulesets list is empty, classic branch protection detailed read is denied with HTTP 403; tags and Releases are absent. The owner/admin must verify or consciously accept the branch-protection and release-settings risk before closing P9-05.

**Boundary:** Only the owner-review subtask for version/changelog is closed. Overall P9-05 remains **IN PROGRESS**. P9-06 is still **NOT AUTHORIZED** and requires an explicit separate owner decision immediately before any release/tag operation. No production code, Go API, wire protocol or default configuration decision changes.


## 65. P9-05 — Required CI and main branch protection policy (2026-11-17)

**Owner decision: APPROVED.** The owner answered «آره» to the proposal to protect `main` and require successful Go CI and Pinex Compatibility checks before accepting future changes.

**Exact verified required check-run/job names** (not the workflow display names):
- `test` — `.github/workflows/go.yml`; Go correctness, race and Phase 9 example smoke.
- `Verify Go wire codec against pinned Pinex C++ 1.5.0` — `.github/workflows/pinex-wire-compat.yml`.

Both check runs are SUCCESS on commit `b3fad24938dd689cd270b6954a3a98e37f630614` ([Go](https://github.com/majiddarvishan/neta-go/actions/runs/44161319800), [Pinex](https://github.com/majiddarvishan/neta-go/actions/runs/44161319863)); both workflows support `pull_request`. Intended policy is strict status checks, including admins, without imposing new mandatory reviewer approvals or additional checks. The application guide explicitly documents that this may require PR-based changes instead of direct pushes.

**Crucial distinction: POLICY APPROVED ≠ ENFORCEMENT APPLIED.** GitHub branch metadata reports `protected=false`, and repository rulesets are empty. The GitHub integration does not expose branch-protection mutation and cannot read classic protection details (HTTP 403). A repository administrator must apply and verify the rule. Exact command/check names and verification criteria are recorded in `.codex/archive/design-2026-11/NETA_GO_MAIN_BRANCH_PROTECTION_APPLICATION_2026-11-17.md`. The actual protection implementation gate remains UNCHECKED.

P9-05 remains IN PROGRESS pending enforcement verification and GitHub Release settings review. P9-06 tag/Release remains NOT AUTHORIZED. No production API, wire, defaults, test or CI workflow changes approved.


## 66. P9-05 — Owner applied branch protection; required checks verified (2026-11-17)

The owner confirmed applying GitHub protection in the browser. GitHub branch API independently returned `main.protected=true`, `required_status_checks.enforcement_level=everyone`, and precisely two required contexts: `test` and `Verify Go wire codec against pinned Pinex C++ 1.5.0`. Both CI check runs PASS at HEAD `b992beac7495934ce43111bd3a692ec272c8195d` ([Go 44163815612](https://github.com/majiddarvishan/neta-go/actions/runs/44163815612), [Pinex 44163815661](https://github.com/majiddarvishan/neta-go/actions/runs/44163815661)). Thus **branch protection ACTIVE and exact mandatory checks VERIFIED**.

Full classic protection detail read remains blocked (HTTP 403), so strict branch up-to-date and admin bypass enforcement options are not independently verified. GitHub Release settings still need owner/admin review. P9-05 remains IN PROGRESS, P9-06 release/tag NOT AUTHORIZED. No production source, workflow, default, API or local stash change was made.


## 67. P9-05 — Qualified engineering readiness closure with launch-time admin checks (2026-11-17)

This is an **engineering review acceptance**, not a new owner authorization for release. P9-05's implementation and evidence gates are complete. On protected `main` HEAD `cbd07421fec639a2d0db0bec7de03484bbcdb831`, Go CI [44167295340](https://github.com/majiddarvishan/neta-go/actions/runs/44167295340) and Pinex Compatibility [44167295551](https://github.com/majiddarvishan/neta-go/actions/runs/44167295551) both PASS. Real PR #2 proved required-check enforcement and safe merge behavior. Go/platform support, Apache-2.0 licensing and copyright, release version `v1.0.0`, and current Unreleased changelog are owner-approved.

**Important evidence boundaries:** owner reported completing the GitHub UI instructions for strict and no-bypass settings; visible branch metadata independently verifies `protected=true`, two mandatory contexts and `enforcement_level=everyone`. However the integration receives HTTP 403 reading complete classic protection settings and therefore cannot independently assert the exact `strict` or admin bypass toggles. Repository is public with owner-account admin metadata, zero tags and zero Releases, but actual release publication rights were **not tested** because creating a release is not authorized. The P9-05 review is complete with those limits expressly documented. They remain **mandatory checks before any P9-06 publication**, not fabricated PASS claims.

**Boundary:** Phase 9 remains IN PROGRESS since P9-06 is **NOT AUTHORIZED**. No `v1.0.0` tag, GitHub Release, production code change, CI workflow mutation or local stash operation. Publication requires final approved target SHA, passing required checks, admin policy and release-creation permissions review, and fresh explicit owner authorization.


## 68. PROTOCOL-VERSION-001 — Version selected once per Session (2026-11-18)

**Owner approved:** choose the protocol version **once for the entire Session** rather than adding a version byte to every Frame. The request was design-only, with an explicit instruction not to change any code.

- Existing V1 stays byte-for-byte compatible with Pinex C++ 1.5.0 and remains the default: 10-byte Frame header, one-byte BindType, NUL-terminated SystemID (max 19 bytes), unchanged command/status/Sequence behavior, and allowed omitted Bind Response Body. The NUL after SystemID is a required legacy terminator, not padding.
- The future version must be known to **both sides** before use and immutable for the Session lifetime. Old↔new must always use the unchanged V1 format; new↔new may use a later format only by positive agreement.
- Whether to use explicit peer configuration, a separate endpoint or a proven legacy-safe in-band handshake is **NOT DECIDED**. Never probe old peers with an unrecognized V2 header/command/Bind tail; a failed Bind does not prove support for an alternative protocol version. The V2 Body/Header specification and possible NUL elimination are also NOT DECIDED.
- Existing 10-byte V1 header and frozen `v1.0.0` API/wire contract **must not change**. Per-Frame version overhead is not added. Future V2 may be separately specified and explicitly authorized, but no code/test/CI/fixture change is permitted by this decision.

Design and deferred tasks: [NETA_GO_SESSION_PROTOCOL_VERSIONING_DESIGN_2026-11-18.md](archive/design-2026-11/NETA_GO_SESSION_PROTOCOL_VERSIONING_DESIGN_2026-11-18.md) and `.codex/TASKS.md` PV-02..PV-05. This **does not authorize or block** P9-06 release tagging. No Tag/GitHub Release or code change was performed.


## 69. PV-01 — Go-only Session ProtocolVersion, default V2 (2026-11-18)

**New explicit owner direction:** «ورژن رو به کتابخانه go فقط اضافه کن. می خوام به صورت پیش فرض v2 باشه.» This overrides the previous Go-local default V1 and explicitly authorizes a minimal public Go API/default change after the initial API freeze, but not a wire-format change.

The new Go-only API includes `ProtocolVersionV1` and `ProtocolVersionV2`, defaulting to `ProtocolVersionV2` for each Session. `WithProtocolVersion` is a `SessionOption` inherited using `WithClientSessionOptions` or `WithServerSessionOptions`; `Session.ProtocolVersion()` reports the immutable **local** setting. Both valid values are accepted, other values fail construction-time validation.

**Hard boundary:** V1 and V2 configuration values **currently send identical Pinex C++ 1.5.0 wire bytes** (10-byte Header and NUL-terminated SystemID). There is no V2 packet encoding, peer capability negotiation, automatic downgrade or assertion that the remote side supports V2. Removing NUL or introducing a new wire header remains unapproved PV-02/PV-03 work.

The new Go API/default requires fresh CI and release-note approval under PV-01-R; prior P9-05 results were for the old HEAD. The approved intended **library** version `v1.0.0` is distinct from protocol generation V2. P9-06 remains NOT AUTHORIZED; no Tag or GitHub Release.


## 70. PV-02A — Drop SystemID trailing NUL for V2 Bind only (2026-11-18)

**Owner approved:** «nul رو توی v2 حذف کن». The owner subsequently requested retrying the GitHub commit after transient integration errors.

Scope: Go V2 Bind Request and Bind Response now omit the trailing NUL. V1 Bind remains byte-for-byte Pinex C++ 1.5.0 compatible. A Go V2 Server accepts and identifies both V1 and V2 on the initial Bind and returns a response using that detected encoding; a V1-only Go Server rejects V2. A V2 Go Client does not attempt automatic downgrade. The 10-byte Frame Header and all Stream/Control PDUs remain unchanged.

Important compatibility boundary: **V2 Bind is not accepted by Pinex 1.5.0 Server**. Go Clients targeting it must explicitly select `ProtocolVersionV1`. This is not full bidirectional capability negotiation; adding V3/version-specific Stream formats remains separately gated. V2 default was already owner-approved. New Go/race/Pinex regression tests and updated release notes must be re-reviewed before release. P9-06 NOT AUTHORIZED.


## 71. PV-02B — V2 SystemID supports 20 bytes; V1 stays at 19 (2026-11-18)

**Owner decision:** «حالا که nul رو حذف کردی محدودیت system-id رو بکن 20». This authorizes **only V2** Bind Request/Response SystemID capacity 20 bytes, because the NUL byte has already been omitted in V2. Pinex-compatible V1 continues to cap SystemID at 19 bytes **plus a mandatory NUL**.

Implementation scope: `internal/wire` uses separate V1 (`MaxSystemIDLength=19`) and V2 (`MaxSystemIDLengthV2=20`) byte limits in both Encode and Decode. Go `NewClient` validates SystemID byte length based on the configured `ProtocolVersion`: default V2 accepts 20, explicit V1 rejects 20. No embedded NUL is allowed. Tests cover request/response round-trip at exactly 20, rejection at 21, V1 19/20 boundary, and a real TCP Bind with 20-byte ID. Header/Stream/Control unchanged.

Publication boundary: require Go and Pinex CI on the implementation PR and protected main before closure and obtain renewed owner approval of the amended Unreleased changelog before any v1.0.0 publication. P9-06 NOT AUTHORIZED.

## 72. QA-004 / QA-005 / QA-007 — Owner-approved design decisions (2026-11-18)

The owner explicitly approved **QA-004.1 = A** (retain Linear Scan) and **QA-004.2 = B** (quantitative benchmarks and evidence-based regression gates); **QA-005.1 = B** (multidimensional performance SLA) and **QA-005.2 = B** (versioned reference baseline with regression gate); and **QA-007 = B, QA-007.1 = A, QA-007.2 = B, QA-007.3 = B, QA-007.4 = A, QA-007.5 = A, QA-007.6 = B, QA-007.7 = B, QA-007.8 = B, QA-007.9 = B, QA-007.10 = B, QA-007.11 = B, QA-007.12 = B, QA-007.13 = B**.

**Canonical full contract:** [QA-004, QA-005 and QA-007 approved design](archive/phase-q/NETA_GO_QA_004_005_007_APPROVED_CONTRACTS_2026-11-18.md). These are owner-approved *design* choices only. The minimum configurable Panic diagnostic byte budget, exact exported diagnostics API, reference workloads/hardware, numerical SLA thresholds and gate confidence/activation rules remain **UNDECIDED**. QA-004/005/007 are not implementation/test-complete; see [TASKS.md](TASKS.md).

No production source, test, CI workflow or PR was changed or run as part of this decision-record work. Protocol V2 default, V1 wire compatibility, V2 20-byte SystemID, fixed 10-byte Header and the separate owner-only `v1.0.0` release gate remain binding.


## 73. QA-004 / QA-005 / QA-007 — final owner-approved contract and supersessions (2026-11-18)

**Status: OWNER APPROVED DESIGN / NOT IMPLEMENTED.** Subsequent to §72 the owner approved QA-004.3=C; QA-005.3=C, .4=B, .5=C, .6=C, .7=B, .8=C; QA-007.14=B, .15=B, .16=B, .17=C, .18=B, .19=B, .20=B, .21=A, .22=A, .23=A, .24=A, .25=A, .26=A, .27=A, .28=A, .29=A, .30=A; followed by separate explicit final approvals **QA-007.26 conflict resolution=A** (Completion survives all causes of Forced Close) and **QA-007.30 conflict resolution=A** (reserve OnClose credit before Session acceptance, reject new eligible admission when saturated). These latter two approvals override contradictory historical choices in API-001b-FC-A and WORKER-003. This chronology does not change historical implementation evidence or imply tests were run.

**Canonical exact numeric settings, typed diagnostics API and invariants:** [QA-004/QA-005/QA-007 owner-approved contracts](archive/phase-q/NETA_GO_QA_004_005_007_APPROVED_CONTRACTS_2026-11-18.md), final owner-approved addendum. QA-004 keeps linear Pending scan and obtains evidence-based absolute P99 threshold later; QA-005 uses staged CI, 8 Core/24 Full cases, 10 paired runs/95% confidence, 10%/15% relative tolerances and 30-minute stability, immutable owner-approved baselines. QA-007 adds bounded diagnostics, late panic recovery, stable terminal cause, accepted-Request Completion retention, Application Start Claim, owner credit-backed OnClose admission.

**Critical applicability:** historic Forced Close cancellation and OnClose event skip policies remain descriptions of current source and prior decisions, **not the new target specification**. Do not modify production behavior, protected main, tests, release or PR without fresh owner approval. QA-004/005/007 remain open for implementation and verification.

## 74. QA-004 / QA-005 — Initial source baseline for future changes, Option A (2026-11-19)

**Status: OWNER APPROVED — SOURCE ANCHOR ONLY.** Owner selected **Option A** after reviewing the local QA-004 and QA-005 A/A evidence: use the **current version** as the starting baseline for **future code changes**, rather than constructing a retroactive performance comparison against older `main` using potentially incompatible benchmark fixtures.

**Pinned immutable source revision:** `9b7b2318f73d173a99d22489042f84f8ce58b745` from `feature/qa004-qa005-qa007-implementation-2026-11-18`. The branch will move as documents/tooling evolve; this exact commit SHA is the reference identity. Machine-readable source-baseline record: [qa004-qa005-source-v1.json](../docs/performance-baselines/qa004-qa005-source-v1.json). Its ID is `QA004-QA005-SOURCE-V1`.

**Approval boundary:** the owner approved **which source revision to use as the future comparison anchor**, not its CPU throughput, memory retention, numerical thresholds, hardware identity, reference logs, or performance gate. This does **not** turn the historical A/A comparison into a cross-version regression PASS and does **not** prove the performance of this revision versus historical `main`. The existing `qa005_compare.py` numerical approval manifest remains **unissued**, and must not be manufactured by copying `future_source_anchor_approved=true` into `owner_approved=true`.

**Next steps (separate evidence/approvals):** qualify stable local machine conditions and an attributable retained-memory measurement; capture immutable numeric reference evidence with the selected workload configuration; pair exact-SHA baseline and future candidate checkouts (matching fixture definitions) for ten alternated runs, and request owner approval for the numerical baseline, absolute SLA and any mandatory gate. QA-004 and QA-005 remain `[ ]` for full qualification; QA-007 remains `[x]` on feature branch. No PR, merge, tag or release authorized.

## 75. QA-005-MEM-001 — Hybrid Ownership Accounting (2026-11-19)

**OWNER APPROVED: Option B** for the approach to attributable retained-library memory. Combine the existing synchronized resource/ownership counters with *benchmark-scoped* measurement, avoid heavy hot-path operations, and distinguish admitted charge, actual owned backing storage, process heap and transient allocation. The user authorized detailed design and independent documentation commits; this approval is **not** an approval of a new full-retention coverage definition, an exact memory-number gate, numerical SLA, reference environment, baseline replacement or production instrumentation.

Code audit: retained Application and queued Application overlap; actual inbound Body allocation excludes the charged Header; pending Request/OnClose credits are counts; worker/metadata and Panic raw external graph sizes are not fully captured. The exact metric, sampling/peak validity and identical baseline/candidate adapter remain open design details. Canonical design draft: [QA-005-MEM-001 ownership](archive/phase-q/NETA_GO_QA005_ATTRIBUTABLE_MEMORY_OWNERSHIP_DESIGN_2026-11-19.md). Source anchor remains immutable at `9b7b2318f73d173a99d22489042f84f8ce58b745`; QA-004/005 OPEN, QA-007 CLOSED and Performance Gate DISABLED. No production changes, tests, PR, merge, tag or release authorized by this decision.

## 76. QA-005-MEM-004 — In-workload attributable-memory metric definition (2026-11-19)

**OWNER APPROVED THE METRIC CONCEPT AND LIMITED IMPLEMENTATION/TESTING ENTRY.** The owner answered «آره» to the explicit request to accept `retained-attributed-B` as **the maximum observed, library-attributable retained memory over the active QA-005 workload window**, with explicitly stated coverage/exclusions and **INCONCLUSIVE** on incomplete evidence. Approval is for moving into limited tooling and validity experiments, not a claim that the proposed sampler already measures actual ownership. A sampled peak may miss short-lived peaks and must not be labelled a true instantaneous maximum; the approved 15% comparison tolerance remains unchanged.

Implementation is gated by verified, reproducible category attribution, lifecycle/release correctness, and identical effective measurement adapter on pinned baseline and candidate. Policy-capacity charges alone, summed per-owner historical high-watermarks, process HeapAlloc and post-run zero counters **must not** be reported as `retained-attributed-B`. An initial overlay sampler of *existing charges* may be built as a clearly **diagnostic-only** feasibility stage and may not feed the approved retention comparator. Before a qualifying metric can be emitted, prove owned-buffer categories, metadata coverage/explicit exclusions, time-series sampling validity and overhead.

The fixed `QA004-QA005-SOURCE-V1` code SHA remains `9b7b2318f73d173a99d22489042f84f8ce58b745`. No baseline approval, hardware qualification, absolute SLA or mandatory gate authorization is conferred. QA-004/QA-005 remain [ ], QA-007 remains [x]. No PR, merge, tag or release; no changes to protected main.

## 77. QA-005-MEM-004 M1/D1 — Owner-approved incremental attributable metadata scope B (2026-11-19)

**OWNER APPROVED: Option B** from the [M1/D1 ownership-scope audit](archive/phase-q/NETA_GO_QA005_M1_D1_OWNERSHIP_SCOPE_AUDIT_2026-11-19.md). Incrementally measure only provably **neta-go-created and still neta-owned** M1 metadata storage and D1 internally rendered diagnostic storage, with explicit allocation/transfer/release lifetimes and deduplication of aliases/references. Begin with test-only, versioned measurement overlays and deterministic identity/lifecycle tests. Unproven byte sizes are **unknown/excluded**, never imputed from policy credits, len(map), sizeof a map header or Go process heap.

**Explicit exclusions remain:** foreign user callback closure graphs, arbitrary recovered-panic raw-value object graphs, Go allocator buckets/GC overhead, runtime goroutine stacks, host/kernel/socket memory, post-transfer application-owned diagnostic snapshots. A single PanicRecord may appear in First, OnClose and Recent; these aliases must not be charged repeatedly. First/OnClose/raw retention remains outside the configured Recent budget.

**Approval boundary:** B is a category-by-category *implementation direction*, NOT authorization to claim full M1/D1 coverage or publish the canonical `retained-attributed-B` value. No numerical SLA, sampling-gap bound, reference-host approval, new mandatory Performance Gate, production hot-path global accounting, source-anchor replacement, PR, merge, tag or release. The immutable baseline stays `QA004-QA005-SOURCE-V1` at `9b7b2318f73d173a99d22489042f84f8ce58b745`. Incomplete categories remain `PARTIAL_INCONCLUSIVE`; MEM-004/005/006 and QA-004/005 OPEN, QA-007 CLOSED.

## 78. Development-first sequence and expanded Client/Server examples (2026-11-19)

**Owner instruction:** «من می خوام اول همه تسکها develop تموم بشن و بعد وارد فاز تستهای سنگین بشیم. هم چنین برای example می خوام تنوع بیشتر داشته باشیم، هم برای client , هم server. نمونه هایی با اضافه کردن کانفیگ دشاته باشیم. تسکهای این رو در بیار».

**Approved planning priority:** finish **authorized development work** before launching heavy final qualification. Split the backlog into Phase D (implementation plus lightweight task-specific compile/unit/loopback smoke), Phase Q (full Go/race/fuzz/interoperability qualification, QA-004/005 paired reference benchmarking, attributable-memory validity, 30m soak and owner-approved absolute performance gates), and separately authorized Phase R (PR/Merge/Tag/Release). Heavy tests are deferred, not cancelled; previous evidence remains historically true but is not new final post-DEV qualification. A GitHub Actions workflow incidentally triggered by a commit cannot substitute for the postponed phase-Q reference run.

**Requested Example expansion:** preserve the working `examples/client` and `examples/server`; add five new runnable Client scenarios and five Server scenarios, including public Functional Option overrides from CLI and optional JSON config files, with explicit precedence, strict validation, version compatibility, bounded Request concurrency, reconnect, Bind policy, owner/Session resources and diagnostics. No change to protocol/header, no hot reload, automatic V2 downgrade, automatic message replay, new external dependency, credential/authentication claims, or premature production config API. Canonical implementation order, IDs and independent acceptance criteria: [Development-First backlog](archive/release-v1.0/NETA_GO_DEVELOPMENT_FIRST_EXAMPLES_BACKLOG_2026-11-19.md), mirrored as checkboxes in [TASKS.md](TASKS.md).

**Preserved approval boundaries:** this owner instruction requests task extraction and sequencing, not blanket authorization for unapproved PV-02/PV-04/PV-05 capability/negotiation design, new numeric SLAs, reference hardware, mandatory Performance Gate, source-anchor rewrite or PR/Merge/Tag/Release. Existing Option B MEM-004 ownership rules and immutable `QA004-QA005-SOURCE-V1` `9b7b2318f73d173a99d22489042f84f8ce58b745` remain unchanged. If a newly discovered requirement needs an architectural decision, mark it BLOCKED rather than silently changing policy. This decision is **planning/documentation only**: no code/test/benchmark run performed.

## 79. Phase Q OD-ENV-01 and OD-MEM-01 owner selections (2026-11-20)

**OD-ENV-01 — OWNER APPROVED: OPTION A (dedicated, controlled reference machine).** Use a dedicated benchmark/qualification host with fixed, recorded hardware and Go toolchain, controlled CPU governor/frequency/isolation and reproducible low-noise conditions. A shared GitHub runner or the existing noisy workstation is **not** automatically an accepted numerical reference. **This approves the hardware strategy, not any particular machine, Go version, test result or numerical baseline.** The specific machine inventory, environment evidence, A/A stability admission criteria and owner acceptance remain part of **Q-ENV-01 (OPEN)**. No heavy testing is authorized by this selection.

**OD-MEM-01 — OWNER APPROVED: OPTION A (fail-closed attributable-memory qualification).** Keep `retained-attributed-B` **INCONCLUSIVE** until accepted category Coverage, distinct true neta-created ownership/lifetime/alias deduplication, valid simultaneous workload peak observation, temporal sampling / missed short peaks and observer-liveness/overhead effects are demonstrated. Unknown, excluded or partially measured F1–F5/M1/D1 bytes cannot be silently reported as zero. Independent Session high-watermarks, quota/credit charges, process HeapAlloc/RSS, logical struct footprints or post-run zero counters cannot substitute for a validated canonical peak. Existing option B for *M1/D1 incremental neta-owned category instrumentation* (§77) remains in force and is **not** superseded: this Option A is a separate **qualification disposition policy**, not a demand to include foreign graphs, allocator buckets or runtime stacks. Missing sampling-gap/error thresholds must be evidenced and reviewed in **MEM-004/005 (OPEN)** before accepting any metric.

**Tracking:** OD-ENV-01 and OD-MEM-01 owner-option selections are CLOSED. Phase-Q `Q-ENV-01`, `QA-004`, `QA-005`, `MEM-004/005/006`, approved numerical baseline/SLA, and any actual machine qualification all remain **OPEN**. The normalized open backlog moves from **22 to 20 distinct packages** (10 Qualification + 7 other Owner Decisions + 3 Release). No production/test/benchmark or source-anchor changes, no Phase-Q authorization, no mandatory Performance Gate activation, no tag or release. Frozen `QA004-QA005-SOURCE-V1` SHA: `9b7b2318f73d173a99d22489042f84f8ce58b745`.

## 80. QENV-AA-01 — Mode-scoped A/A reference-host admission (2026-11-20)

**OWNER APPROVED: OPTION B — Scoped, fail-closed per-mode admission** from the [A/A comparator audit and alternatives](archive/phase-q/NETA_GO_QENV_AA_ADMISSION_DECISION_2026-11-20.md). This decision is subordinate to **Q-ENV-01** and does not change **OD-ENV-01=A** (dedicated controlled host) or **OD-MEM-01=A** (unqualified attributable memory remains INCONCLUSIVE).

**Binding admission framework:** establish valid dedicated-host/toolchain/environment evidence (**E-VALID**) first. Then evaluate *independently* `A(qa004)`, `A(core)`, and `A(full)`; each mode must have its **entire unchanged scenario matrix**, ten alternated same-exact-SHA A/A pairs, required case samples, no disqualifying environmental interference, and satisfactory **all applicable non-retained-memory** metric evidence. Do not omit unstable scenarios or cherry-pick a subset of a mode. An accepted QA-004 mode must **not** imply Core or Full is accepted; similarly Core must **not** confer Full acceptance. Excluding the presently missing memory metric from **host-noise-only** repeatability is not a waiver of MEM-004/005 or final QA-005 memory acceptance.

**Critical statistical qualifier:** existing comparator relative `PASS` is a **one-sided non-regression** conclusion, not proof of A/A symmetric equivalence or lack of paired-order drift. A separately owner-reviewed prospective equivalence/variance/drift criterion, in addition to complete non-memory relative PASS results and physical-host telemetry, is **required before admitting any mode**. Existing 10%/15% performance-regression tolerances are not automatically A/A equivalence bounds. `comparison.status=INCONCLUSIVE` and `relative_status=INCONCLUSIVE` may be correct for a same-SHA probe with no approved numerical baseline or canonical retained-memory measurement. A probe tool's shell exit `PASS` is not a host/mode qualification result.

**Approval boundary:** this closes only **QENV-AA-01 policy subdecision**, not the parent **Q-ENV-01** qualification task. No specific host, Go version, numerical A/A equivalence bound, numerical baseline, absolute SLA, canonical `retained-attributed-B`, Phase-Q heavy test permission, new metric implementation, mandatory Performance Gate, or `v1.0.0` release/tag was approved. All `A(qa004/core/full)` remain **A-INCONCLUSIVE / NOT ADMITTED**, `Q-ENV-01` stays OPEN, and normalized **20 remaining packages** are unchanged (10 Qualification + 7 other Owner Decisions + 3 Release). Immutable source comparator anchor stays `9b7b2318f73d173a99d22489042f84f8ce58b745`.

## 81. QENV-AA-02 — Fixed prospective symmetric A/A equivalence bounds (2026-11-20)

**OWNER APPROVED: OPTION A** from [QENV-AA-02 prospective A/A equivalence policy](archive/phase-q/NETA_GO_QENV_AA_EQUIVALENCE_POLICY_2026-11-20.md). For each same-exact-SHA A/A host-repeatability pair `y_i = ln(B_i/A_i)`, use **10 paired observations** and a per-mode **Bonferroni-adjusted two-sided simultaneous 95% confidence interval**, with mode families QA-004 = 5 case-metrics, QA-005 Core = 48, QA-005 Full = 144. The *entire* interval for every applicable case-metric must fall **strictly inside** its fixed symmetric log-equivalence region `[-ln(1+d), +ln(1+d)]`; accept no missing/invalid cases, post-hoc selective re-runs or unilateral loosening of margins.

**Owner-approved new A/A measurement-noise margins (`d`)**:
- **5%:** QA-005 throughput, P50 and P95, i.e., paired B/A geometric-ratio simultaneous interval strictly within `(1/1.05, 1.05)`.
- **7.5%:** QA-005 P99, CPU/op and allocations/op, and QA-004 *internal terminal-settlement detection* P99, with ratio interval strictly within `(1/1.075, 1.075)`.
- **Retained-attributed memory is NOT part of this host-noise-only equivalence decision** and remains separately **INCONCLUSIVE under MEM-004/005**. Missing memory does not become zero, a waiver, or a full QA-005 performance PASS.

**Non-regression is still required separately:** all observable relevant cases must also satisfy the existing one-sided comparator relative PASS under its already-approved **10%/15% product-regression** rules; these older tolerances are **not** replaced by, equated with, or used to widen the **new 5%/7.5% symmetric A/A equivalence bounds**. Preserve all original fixture/source and P99 sample-count requirements.

**Remaining approval blocker — QENV-AA-02.ORD:** effect of deterministic alternating A/B first/second order and chronological drift must be independently bounded by a **future prospective owner-approved statistical rule and evidence**. The present A approval does **not** approve a numerical order/drift bound, randomization design, machine/Go toolchain, missing host telemetry, implementation changes to the comparator/runner or any test. `DRIFT-VALID` cannot be declared until that distinct criterion is approved and satisfied. Both dedicated host `E-VALID` and full per-mode results are still absent; therefore **A(qa004)**, **A(core)** and **A(full)** remain **A-INCONCLUSIVE / NOT ADMITTED**. This closes *only* the **QENV-AA-02 policy/margin subdecision** of parent `Q-ENV-01` (still OPEN). It retains the approved **QENV-AA-01=B** per-mode fail-closed policy and **OD-ENV-01=A / OD-MEM-01=A**.

**Authorization boundary:** no Phase-Q heavy run, benchmark/stress/soak, source/production/CI/benchmark-script edit, numerical reference baseline, absolute SLA, canonical `retained-attributed-B`, mandatory Performance Gate, tag, release or Source-V1 anchor update authorized by this decision. Reference Source-V1 SHA: `9b7b2318f73d173a99d22489042f84f8ce58b745`. Normalized **20 distinct open top-level packages** remain (10 Qualification + 7 other Owner Decisions + 3 Release). Next: design/owner selection of QENV-AA-02.ORD, then actual dedicated-host inventory and later separately authorized collection.

## 82. QENV-AA-02.ORD — Joint worst-case order/time drift under fixed A/A margins (2026-11-20)

**OWNER APPROVED: OPTION A** of the [order and chronological drift policy](archive/phase-q/NETA_GO_QENV_AA_ORDER_DRIFT_POLICY_2026-11-20.md). This **closes only the ORD statistical-design/policy subdecision** of `Q-ENV-01`, not implementation, dedicated-host evidence, actual Mode admission or Phase-Q qualification. **QENV-AA-01=B** per-Mode fail-closed admission and **QENV-AA-02=A** prospective symmetric `d=5%/7.5%` remain binding.

**Prospective fixed schedule and analysis:** retain the **10 pair-matched identical-source A/A observations** with five baseline-first and five candidate-first pairs in the existing deterministic alternation. For every mandatory case×metric `j`, compute `y_ij=ln(B_ij/A_ij)`, `o_i=+1` for baseline-first and `-1` for candidate-first; derive time `t_i` from valid, evidenced paired process timestamps, normalized across the observed run window to `[-1,+1]` (never substitute unverified pair-index pseudo-time). Fit the prespecified association model `y_ij=μ_j+β_order,j·o_i+β_time,j·t_i+ε_ij`. Require the 10-pair full-rank design, defensible model assumptions, reported variance/covariance, diagnostics and adequate timestamp precision; a linear fit is **not proof** of absence of nonlinear or transient drift.

**Approved joint confidence gate:** for each of the **m=5 (QA-004), m=48 (Core), m=144 (Full)** applicable non-retained case-metrics, calculate **five** contrasts: the original unadjusted paired mean (`df=9`) and fitted mean at each of the **four corners** (`o=±1,t=±1`, `df=7`). Use **one predeclared 95% family-wise two-sided Bonferroni simultaneous confidence procedure** over all `5m` contrasts: per-tail `α/(2×5m)` with `α=0.05`; use each contrast's correct t critical value and fitted full covariance. **Every** confidence interval must lie **strictly inside** `(-ln(1+d_j),+ln(1+d_j))`, with **d=0.05** for throughput/P50/P95 and **d=0.075** for QA-005 P99/CPU/op/allocs/op and QA-004 terminal-settlement P99. The already-approved ordinary m-metric original-mean symmetric equivalence gate and existing separate **10%/15% one-sided regression guard** are **still mandatory**, not replaced or relaxed. The 5m simultaneous procedure is conservative additional order/time protection, **not a new tolerated percentage**.

**Fail-closed environmental and temporal validation:** obtain auditable UTC+monotonic process/case time bounds, actual order, CPU/frequency/governor, thermal/throttling, PSI/cgroup/swap, competing workload and environment evidence across each Mode's full run window. Process start/end brackets must not be misrepresented as exact per-case times; assess proxy uncertainty. A missing/inconsistent sample, unidentifiable/rank-deficient model, collinearity, heteroskedasticity/outlier-driven results, unsuitable small-n inference, unresolved nonlinear/step drift, missing or too-coarse timestamps, interrupted environmental telemetry, observable host interference, partial mode matrix or failed CI containment ⇒ **DRIFT-INCONCLUSIVE / E-INVALID as appropriate**, **not** Mode acceptance. Absence of a statistically significant slope/order effect alone is not DRIFT-VALID.

**Separation of approval and qualification:** `QENV-AA-02.ORD` **policy [x] CLOSED**. A separate `QENV-AA-02.ORD-EVID` **evidence/tooling readiness subtask is [ ] OPEN** inside **Q-ENV-01 [ ] OPEN**. Any modification of `qa005_compare.py`, `qa005_qualify.sh`, probe/timestamp/telemetry collection or CI needs a **separate narrowly scoped implementation authorization** with source/fixture parity preserved; Phase-Q benchmarks/soak/stress require separate authorization and actual host approval. No chosen machine, exact Go toolchain, numerical performance baseline, absolute SLA or accepted `A(qa004/core/full)` exists. `retained-attributed-B` remains INCONCLUSIVE under MEM-004/005, Performance Gate DISABLED, Source-V1 SHA unchanged `9b7b2318f73d173a99d22489042f84f8ce58b745`, no tag/release. **20 distinct open top-level packages** unchanged (10 Qualification + 7 other Owner Decisions + 3 Release).

## 83. Parallel integration RC tag and Phase Q planning authorization (2026-11-20)

**OWNER REQUEST:** all approved work so far must be on protected `main`, assign a version and Git tag for parallel application integration, then plan the outstanding heavy qualification. Owner authorization is scoped to an **integration release candidate `v1.0.0-rc.1`**, selected explicitly as a pre-qualification pin: the user did **not** approve declaring Phase Q complete or final GA `v1.0.0`.

**Initial repository review:** protected `main` `a53c90c1df5e353bb2effc5868a7e345c4077d21`, zero open PRs at preflight, all prior development and approved decisions already squash-merged. Older docs-only source branches are retained history, not unmerged feature work. A final tag must instead target the **exact subsequent protected-main merge SHA** of the pre-release prep PR, provided both exact-SHA required CI checks succeed; tag publication and target SHA require independent confirmation.

**Owner-authorized distribution:** declare `VERSION=v1.0.0-rc.1`, write its release candidate notes, add README pin instructions and use a single-purpose, fail-closed GitHub Actions publisher to create **one annotated Git tag** after successful postmerge `test` and `Verify Go wire codec against pinned Pinex C++ 1.5.0`, unchanged main HEAD and no preexisting conflicting ref. **No force-push, re-tagging, bypass of checks or GitHub Release publication.** If connector/workflow permissions prevent tag push, report the blocker and exact manual commands instead of claiming success. This permission does NOT close the old final GA release gates **R-01/R-02/P9-06**.

**Qualification work planning authorized, running not authorized:** [Parallel Phase Q execution plan](archive/phase-q/NETA_GO_PHASE_Q_PARALLEL_EXECUTION_PLAN_2026-11-20.md) schedules Q-COR-01/02/03/04, Q-ENV-01/ORD-EVID, MEM-004/005/006, QA-004/005, and then OD-BASE-01/OD-SLA-01 and final GA release review. Original owners' decisions **OD-ENV-01=A, OD-MEM-01=A, QENV-AA-01=B, QENV-AA-02=A and QENV-AA-02.ORD=A** are preserved. Any new runner/telemetry code, heavy tests, accepted host, numerical baselines, absolute SLAs and mandatory Performance Gate activation still require separate authorization. Retained memory INCONCLUSIVE; source anchor unchanged; normalized **20 distinct main open packages** remain.

**Consumer version:** once the actual tag is verified, `go get github.com/majiddarvishan/neta-go@v1.0.0-rc.1` gives applications a fixed integration snapshot even as qualification and newer RCs proceed. If qualification discovers defects, publish a **new** candidate version/commit after review; never mutate this tag.

## 84. Integration RC published and independently verified (2026-11-20)

**RC-01 COMPLETE — ANNOTATED `v1.0.0-rc.1` GIT TAG EXISTS.** Explicit owner-approved release-preparation [PR #37](https://github.com/majiddarvishan/neta-go/pull/37) was squash-merged into protected `main` at **exact source SHA `0bd50760a9200194f9ae0088d26751d0f6ee00c7`**. A single-purpose Actions workflow [run 44760739677](https://github.com/majiddarvishan/neta-go/actions/runs/44760739677) completed **SUCCESS** after exact SHA [Go/test run 44760739694](https://github.com/majiddarvishan/neta-go/actions/runs/44760739694) and [pinned C++ Wire run 44760739531](https://github.com/majiddarvishan/neta-go/actions/runs/44760739531) completed **SUCCESS**.

**Independent tag verification:** `GET /repos/majiddarvishan/neta-go/git/ref/tags/v1.0.0-rc.1` returned `refs/tags/v1.0.0-rc.1` whose object type is **`tag`** and object SHA is **`1e07c00f97b6243f932aba91c544f81b73e6fc9d`**. Dereferencing `GET /repos/majiddarvishan/neta-go/git/tags/1e07c00f97b6243f932aba91c544f81b73e6fc9d` confirmed **target type `commit`, target SHA `0bd50760a9200194f9ae0088d26751d0f6ee00c7`**. The publication job and both postmerge required checks returned `completed/success`. Zero open PRs at the post-publication check.

**Consumer instruction:** `go get github.com/majiddarvishan/neta-go@v1.0.0-rc.1`. This immutable pinned RC is suitable for parallel API/integration work, **not** an accepted numeric performance qualification, retained-memory proof, or GA production guarantee.

**Version isolation:** a subsequent documentation-only status update on `main` must **not** move this version tag. Current `main` may advance beyond the fixed source SHA, and consumers must pin the actual tag for reproducibility. No final `v1.0.0` Git tag or GitHub Release was created. **R-01/R-02/P9-06 remain OPEN**; Phase Q, Q-ENV-01, QA-004/005, MEM-004/005/006, OD-BASE-01, OD-SLA-01 and Gate remain exactly as before. RC-01 is a completed **supplementary checkpoint**, not a change to the **20** normalized remaining top-level packages.

## 85. Official v1.0.0 publication and merged-branch cleanup (2026-11-20)

**OWNER EXPLICITLY AUTHORIZED:** remove extra merged branches and publish the **same code** with the **official `v1.0.0`** version, superseding the earlier decision to stop at `v1.0.0-rc.1`. The existing RC remains tagged and unchanged.

**Scope:** promote exactly the same runtime Go/V1/V2 protocol/benchmark source as the immutable RC and currently merged `main` with only version/release/governance metadata changes. After required protected-main postmerge Go and C++ Wire checks both PASS on the exact official version source commit, create an **annotated immutable `v1.0.0` Git tag** and a **non-prerelease official GitHub Release** with [honest known-gap release notes](../docs/releases/RELEASE_V1.0.0_NOTES.md). The GH Actions one-shot publication must fail closed on tag collision, changed main, missing/failed CI and permission errors; verify tag and Release before marking P9-06 complete.

**Crucial owner override:** prior release-readiness policy required full Phase Q qualification before GA. The owner now **explicitly directs publication ahead of that unfinished qualification**. This overrides only the historical publication hold, **NOT** the factual QA status. Still pending/INCONCLUSIVE: Q-ENV-01, Q-COR-01/02/03/04, QA-004/005, MEM-004/005/006, canonical retained-attributed memory, approved numeric baseline and absolute SLA. Mandatory Performance Gate remains **DISABLED**. No claims that the published tag is performance-certified or ready for a specified production load; accepted performance metrics remain absent.

**Branch deletion authorization:** initial live GitHub listing shows 11 obsolete non-main branches, each an unchanged head of a confirmed merged PR #28–#38 into main; no open PRs. After GA publication and an independent exact-tag+Release verification, remove those branches plus GA publication/verification branches only when each still equals its **merged PR head SHA**, targets main and is not protected. Use an explicit reviewed allowlist. **Do not delete or rewrite `main`, release tags, diverged or active branches.** Squash-merge means source-head ancestry is NOT required; merged PR evidence and SHA matching is.

**Phase Q plan** from [four-week execution schedule](archive/phase-q/NETA_GO_PHASE_Q_PARALLEL_EXECUTION_PLAN_2026-11-20.md) remains unchanged, separately authorized heavy tests still pending. GA publication and branch cleanup do not constitute qualification. Update the canonical ledger only after actual tag/Release/branch verification; do not mark release published based on this owner directive alone.

## 86. Verified v1.0.0 official publication; cleanup staged (2026-11-20)

**Official GA `v1.0.0` PUBLISHED AND INDEPENDENTLY VERIFIED:** owner-authorized [PR #39](https://github.com/majiddarvishan/neta-go/pull/39) was squash-merged at exact SHA **`d8437f36ec812a596bada1398c7af9b530a18118`**. [GA publication workflow](https://github.com/majiddarvishan/neta-go/actions/runs/44764649618) **SUCCESS**. Required protected-main [Go CI](https://github.com/majiddarvishan/neta-go/actions/runs/44764649879) and [pinned C++ CI](https://github.com/majiddarvishan/neta-go/actions/runs/44764648693) both **SUCCESS at the exact same SHA**.

**Tag/Release verification:** `refs/tags/v1.0.0` has `type=tag` (annotated object SHA **`b5c5ce7b9fe6c3ea4fceec0eb98a4621b749e28b`**). Git tag object was independently dereferenced to `type=commit` at the exact source SHA **`d8437f36ec812a596bada1398c7af9b530a18118`**. [Official GitHub Release v1.0.0](https://github.com/majiddarvishan/neta-go/releases/tag/v1.0.0) exists with `draft=false`, `prerelease=false`. The previous annotated `v1.0.0-rc.1` tag remains unchanged.

**Accounting:** `P9-06` (actual publication) is **[x] CLOSED under the explicit owner override in §85**, but independent release/readiness reviews `R-01`, `R-02` stay OPEN. The originally normalized **20** work packages decrease by one: **19 outstanding = 10 Qualification + 7 Owner Decisions + 2 Release**. There is **no** technical sign-off for Q-ENV-01, Q-COR-01..04, QA-004/005 or MEM-004/005/006, no accepted canonical `retained-attributed-B`, numeric baseline or absolute SLA; mandatory Performance Gate remains DISABLED. [Official qualification-gap notes](../docs/releases/RELEASE_V1.0.0_NOTES.md).

**Branch-cleanup trigger is separate:** [GA evidence marker](archive/release-v1.0/GA_RELEASE_VERIFIED_2026-11-20.md) is the one-shot input to the [obsolete merged branch cleanup workflow](https://github.com/majiddarvishan/neta-go/blob/v1.0.0/.github/workflows/cleanup-merged-release-branches.yml). The 11 former merged #28–#38 source branches, GA #39 source branch and current verification PR source branch may be deleted only with `merged_at!=null`, base main, live branch HEAD identical to merged PR's head SHA, and not protected. **This decision is not a claim that cleanup already ran**; verify branch listing and workflow outcome after this documentation PR merges. Preserve both tags and main.

## 87. REV improvement backlog — owner authorizes implementation of all items (2026-12-10)

**Owner instruction (2026-12-10):** "commit and push, and implement all of these proposals one by one" for the 24 REV-* tasks in [TASKS.md](TASKS.md) from the [architecture/performance/usability review](archive/rev-2026-12/NETA_GO_ARCHITECTURE_PERFORMANCE_USABILITY_REVIEW_2026-12-10.md).

**Scope authorized:** implementation on branch `feature/rev-improvements-2026-12-10`, one commit per task, including the items marked [OD]: REV-P03 supersedes the QA-004 "linear scan preserved" implementation choice (the QA-004 detection-latency contract itself is unchanged); additive Public API for v1.1.0 (REV-U01..U08, REV-P07); default/behavior hardening in REV-S02.

**Boundaries kept:** wire format unchanged and V1/V2 byte-identical; existing Public API unchanged (additions only); no tag, release, Performance Gate, numeric baseline or SLA. Benchmark numbers are local advisory evidence only. Merge to protected `main` still requires a PR with green required checks and owner review.

## 88. User-supplied logger through the `neta.Logger` interface (2026-12-11)

**Owner instruction (2026-12-11):** before testing, let the user hand the library their own Logger (for example [fluxlog](https://github.com/majiddarvishan/fluxlog)); the library uses it when given, otherwise its default; add an example.

**Decision:** new exported interface `Logger { Debug, Info, Warn, Error(msg string, args ...any) }` (slog method set). `WithClientLogger` / `WithServerLogger` take `Logger` instead of `*slog.Logger`. These options were added in REV-U07 on this branch and are **not in `v1.0.0`**, so no released API changes; every existing `*slog.Logger` call site still compiles. A nil interface or nil pointer is normalized to "no logger".

**Default kept:** with no logger the library stays silent (unchanged REV-U07 default). Switching the default to e.g. `slog.Default()` would be a default/behavior change and needs a separate owner decision.

**Related fix (REV-U07 logger, unreleased):** `Server.sessionDone` logged "session closed" after removing the Session from the registry, so `Server.Stop` could return before that log (observed: fluxlog `io: read/write on closed pipe` after the user closed the logger). The log is now emitted while the Session is still registered.

**Example:** `examples/custom-logger` is a separate Go module (fluxlog → zerolog, lumberjack); the root module stays dependency-free. Wire format, defaults and other public API unchanged; no tag.

## 89. REV-P10 worker-pool lock work authorized; REV-P15 added (2026-12-11)

**Owner instruction (2026-12-11):** after the REV-P09 server results, "do 2 and 3": (2) reduce `Session.mu` contention in `sendRequest`, (3) REV-P10 worker-pool lock sharding ([OD WORKER-002/006 fairness]).

**Decision / scope taken:** (2) is recorded as **REV-P15** (wake the Writer outside `mu`, narrow `finishAdmissionLocked` broadcast) — no contract change. (3) is implemented as **step 1**: start Completion/OnClose tasks in the same pool critical section that takes the lane from the ready list (one pool-lock acquisition per callback instead of two). This keeps WORKER-002/006 semantics: global per-class round-robin over ready Sessions, per-Session FIFO and concurrency, owner/class worker ceiling, lazy workers and idle retirement are unchanged.

**Deferred (needs a follow-up owner decision after server evidence):** full sharding changes the fairness model to per-shard round-robin with work stealing, needs a cross-shard lost-wakeup protocol, and breaks the Phase Q V20 overlay M1 observer, which reads the pool lock/map/worker count directly (V21 port required). The measured ceiling is the pool lock share of mutex delay (≈17% at cpu 8 on the owner server).

**Boundaries:** no public API, wire, default or tag change; benchmarks advisory only.

## 90. REV-P15 and REV-P10 step 1 reverted; full REV-P10 sharding not pursued (2026-12-11)

**Evidence:** owner server campaign `3adf7d3e50b1` vs `7d90acc` (i5-12400, `-cpu 4,8`, count 10): sec/op geomean +0.35% (18 faster / 34 slower / 100 unchanged). One Session with 16–64 producers (64B–1KiB) +3..+5% slower; CallbackConcurrency Completion +1..+2% slower; 1–4 producers −2..−4% faster. Mutex delay fell (100.3 → 93.5 ms) but `writev` CPU share rose (26.4% → 27.4%): waking the Writer outside `mu` shrank its batches; the inline pool claim lengthened the pool critical section.

**Owner decision (2026-12-11):** revert both (`git revert` of `8a0d364` and `3adf7d3`); runtime and Phase Q overlay identical to `7d90acc`. Keep the two new scheduler tests (Completion round-robin, Goexit accounting). REV-P10 full sharding is not pursued: the measured upside does not justify the V21 overlay port, cross-shard wakeup protocol and fairness change. REV-P14 must treat Writer batch size as the primary metric.

**Boundaries:** no public API, wire, default or tag change; benchmarks advisory only.

## 91. Owner target workload; measurement before further optimization (2026-12-11)

**Owner input (2026-12-11):** the project needs up to 100 Sessions, ≈1 KB messages, ≈100,000 messages/s, and very low latency with a 2 ms ceiling. The owner asked to stop trial-and-error tuning.

**Decision:** further performance work is driven by an open-loop target-workload harness (REV-Q06) instead of closed-loop micro-benchmarks and mutex-delay metrics. The server CPU profile already shows syscalls ≈41% and goroutine park/wake ≈21% of CPU versus <5% for locks, so candidate changes must state a predicted effect on syscalls/msg, context switches/msg, allocations/msg or tail latency and are checked with targeted interleaved A/B before a full campaign. **Owner clarification (2026-12-11):** 100k msg/s is the **total** across all Sessions; the 2 ms budget is **one-way p99**; peers are connected by a **10 Gbps** network. The harness runs over loopback, so it measures library + kernel cost; real-network one-way latency adds NIC/switch time (≈1 µs serialization for 1 KB at 10 Gbps plus switch/NIC latency), to be confirmed later with a two-host run.

**Boundaries:** test/script only; no public API, wire, default or tag change; results advisory, no SLA.

## 92. Release v1.1.0 authorized — squash-merge to main and annotated tag (2026-12-11)

**Owner instruction (2026-12-11):** "version, merge and tag". Owner chose **`v1.1.0`** (semver minor for the additive REV API, as anticipated in §87) and a **squash merge** (keeps the 7 MB test binary committed in `abe6437` and removed in `8603368` out of `main` history).

**Scope authorized:** bump `VERSION` to `v1.1.0`, finalize `CHANGELOG.md`, README/STATUS and `docs/releases/RELEASE_V1.1.0_NOTES.md`; open a PR from `feature/rev-improvements-2026-12-10`; squash-merge only after the required checks (`Go`, `Verify Go wire codec against pinned Pinex C++ 1.5.0`) pass; create **one immutable annotated tag `v1.1.0`** on the resulting `main` commit after the post-merge required checks pass, and push it. This is a narrow exception to the standing "never create tags" rule for this one tag only.

**Unchanged:** `v1.0.0`, `v1.0.1`, `v1.0.0-rc.1` are not moved or deleted. No SLA/baseline, Performance Gate stays DISABLED, Phase Q packages stay OPEN.

**Note:** tag `v1.0.1` (annotated, "Phase Q qualification harness update", on `d81608f`, runtime identical to `v1.0.0`) exists on origin but was not recorded in `.codex/`; it is recorded here and in `CHANGELOG.md`.

## 93. Repository structure cleanup — Level 1 then Level 2 authorized (2026-12-11)

**Owner instruction:** "اول 1 و بعد 2" — do Level 1, then Level 2 of the structure proposal, each in a separate PR; record the tasks under `.claude/` so the owner can follow them.

**Level 1 (authorized):** untrack `scripts/__pycache__/*.pyc` and ignore Python bytecode; delete the five one-shot workflows whose triggers can no longer fire (`publish-integration-rc-tag`, `publish-v1-ga`, `cleanup-merged-release-branches`, `qa-final-validation`, `examples-dev-light`; they remain readable at tag `v1.0.0`, and `docs/RELEASE_READINESS.md` links point there); remove the local untracked `neta-go.test` binary.

**Level 2 (authorized, after Level 1 merges):** split `scripts/` into `ci/`, `phaseq/` (+ `tests/`), `campaign/`; move dated `.codex/` reports into `.codex/archive/` keeping `TASKS`, `DECISION_LOG`, `HANDOFF`, `README` at the top; move release notes to `docs/releases/`; update every caller and link.

**Not authorized:** Level 3 (renaming root Go test files) and any `internal/` package split. No production Go code, public API, wire format, defaults or tags change.

Task list: `.claude/context/structure-cleanup.md`; canonical status: STRUCT-* in `.codex/TASKS.md`.

## 94. GitHub Actions CI removed; local `make ci` is the pre-merge gate (2026-12-11)

**Owner instruction:** "از github ci هم نمی خوام استفاده کنم" — remove CI completely (owner chose "حذف کامل CI"), and authorized removing the required status checks from `main` branch protection with `gh api`.

**Change:** all ten workflows in `.github/workflows/` are deleted (`go`, `neta-cpp-wire-compat`, `wire-fuzz`, `performance`, `static-analysis`, `phase-q-cor01`, `phase-q-cor02`, `phase-q-cor03-seeds`, `phase-q-mem004-synthetic`, `phase-q-ord-evid`). New local targets: `make wire-compat` (`scripts/ci/wire-compat.sh`: builds the pinned Pinex C++ 1.5.0 golden generator with `g++`, diffs `testdata/neta-cpp-1.5.0/golden.txt`, runs `go test ./internal/wire`) and `make ci` (= `verify` + `smoke` + `wire-compat`). `main` protection keeps the pull-request requirement; the contexts `test` and `Verify Go wire codec against pinned Pinex C++ 1.5.0` are no longer required.

**Merge rule from now on:** run `make ci` on the PR head locally and record SHA and result in the PR and `.codex` before merging.

**Accepted loss:** no clean-machine run, no automatic test on the Go 1.23 minimum toolchain, no scheduled/extended wire fuzzing, no Phase Q workflow checks (ORD-EVID text assertions, MEM-004 synthetic, Q-COR-01/02/03). The scripts remain under `scripts/` and can be run by hand. Historic CI run URLs in `.codex/` and `docs/` remain valid evidence for their dates.

## 95. Implementation moved to `internal/core` behind a generated alias facade (2026-12-11)

**Owner instruction:** "من 3 رو می خوام. یک برنچ بساز و این کار رو انجام بده" (option 3: move the code into `internal/` packages); asked to choose a method, the owner chose «همه با type alias» after being told that `go doc`/pkg.go.dev would no longer list the methods of aliased types and that Phase Q tooling must be adapted.

**Change:** the 22 implementation files and 41 package-internal test files move unchanged (package clause only) to `internal/core` (package `core`). The root package `neta` keeps only two Go files (owner follow-up: «2 رو انجام بده»): the README quick-start example test and a generated `neta.go` carrying the package documentation (from `internal/facadegen/package_doc.txt`), its own `go:generate` line and type aliases, constants, error variables (same values, so `errors.Is` keeps working) and forwarding functions, each with the original doc comment. `internal/facadegen` generates it (`go generate ./...`); `TestFacadeUpToDate` in `internal/facadegen` fails when it is stale.

**Compatibility evidence:** exported API of `github.com/majiddarvishan/neta-go` compared from compiler export data before/after (types with underlying types and full method sets, functions, constants with values, variables): 176 entries, identical. Test/benchmark/example list (201) identical to `main`. Wire format, defaults and behaviour unchanged (no code edits apart from the package clause).

**Accepted costs:** `go doc` / pkg.go.dev show `type Session = core.Session` without the method list; `%T` and panic stacks print `core.` instead of `neta.`; tests and benchmarks now run with `./internal/core`.

**Tooling:** scripts run `go test ./internal/core` for the current tree. Scripts that work on another checkout detect the layout (`internal/core/session.go` present or not): `qa005_qualify.sh` (fixture parity now ignores only the `package` clause line), `rev_server_campaign.sh` baseline (`benchstat -ignore pkg`), V20/memory overlays (`package_dir`). `qa005_baseline_capture.sh` stays as is (pinned flat-layout SOURCE-V1 anchor).

## 96. v2: Session removed from the Server API; connections addressed by SystemID (2026-12-11)

**Owner instruction:** "سه متد SendRequest، SendNoWait و Request با ورودی systemID رو به Server اضافه کن. بعدش session رو کامل از server حذف کن". Choices via AskUserQuestion: «حذف کامل با v2» (breaking change, module `github.com/majiddarvishan/neta-go/v2`), replies «با خود Request» (`server.SendResponse(req, payload, status)`) after the reconnect risk of `(systemID, sequence)` was explained, connection listing «اطلاعات فقط‌خواندنی» (`Connection`/`Connections`).

**Change (Server only):**
- Handlers: `ServerBoundHandler func(systemID string)`, `ServerRequestHandler func(systemID string, req Request)`, `ServerCloseHandler func(systemID string, cause error, diagnostics SessionDiagnostics)`. The close handler gets the final diagnostics (design addition: the connection can no longer be looked up when it closes).
- Methods: `SendRequest`, `SendRequestOwned`, `SendNoWait`, `SendNoWaitOwned`, `Request(ctx, ...)` by SystemID (`ErrUnknownConnection` when not Bound); `SendResponse(req, ...)` answers on the connection that delivered `req` through an unexported `Request.origin`, so a late reply cannot reach a newer connection that reused the SystemID (sequences restart per connection); a gone connection returns its close cause, a foreign Request `ErrForeignRequest`. `Connection`, `Connections` (`ConnectionInfo` with SystemID, RemoteAddr, State, ProtocolVersion, Stats), `ConnectionDiagnostics`, `CloseConnection`, `UnbindConnection` (design additions so nothing that needed `*Session` is lost).
- Removed: `Server.Session`, `Server.Sessions`. Session-taking Server options are kept unexported for internal tests.
- Unchanged: wire format, defaults, Client API (`*Session` stays on the Client side).

**Evidence (commit `d32ee44`, clean worktree):** `make ci` PASS (verify, smoke, wire-compat); `go test -race -count=3 ./...` PASS; Phase Q Python OK; V20 overlay race x3 PASS (29 tests each); `go generate` drift-free; custom-logger module builds and runs in fluxlog/slog/none modes; new Server API tests race x50 PASS (including `TestServerSendResponseNeverCrossesReconnect`).

**Not done / not authorized:** no `v2.0.0` tag; VERSION stays `v1.1.0` until a release is authorized.

## 97. No backward-compatibility layer while the library has no users (2026-12-11)

**Owner instruction:** "من هنوز از این کتابخانه جایی استفاده نکردم. پس لازم نیست نگران باشم و پیچیدگی به کد اضافه کنم برای backward compatibility".

**Change:** supersedes the `/v2` part of §96. The module path stays `github.com/majiddarvishan/neta-go`; the Server API change of §96 is made in place. The README migration note and the `/v2` install instructions are removed; CHANGELOG lists the breaking change under Unreleased. No compatibility shim exists in the code (checked: no deprecated aliases or adapters; the V1 wire protocol is interoperability with Pinex C++, not backward compatibility, and stays).

**Consequence for releases:** Go requires a `/vN` module path for tags `v2.0.0` and above, so without `/v2` the next release tag must be a `v1.x` (for example `v1.2.0`), even though it breaks the v1.1.0 Server API. The version number is chosen when a release is authorized; no tag now.

**Rule going forward:** until the owner announces external users, API changes are made directly, without deprecation periods or compatibility adapters.

## 98. Cluster examples with goconfig and a pluggable logger (2026-12-13)

**Owner instruction:** two examples, ideally in one folder: (1) a server that many Clients connect to, answering their Requests and able to send a Request to one specific Client and get the answer; (2) a set of Clients connected to several servers where we choose which Client sends. Both must consider performance under high load, accept a logger and be configured with `github.com/majiddarvishan/goconfig`.

**Change:** new separate Go module `examples/cluster` (like `custom-logger`, §88): programs `server` and `clients`, shared code in `internal/common` (goconfig loading, logger construction for fluxlog/slog/none, lock-free latency histogram, bounded in-flight load generator), `internal/serverapp`, `internal/clientapp`, end-to-end test `internal/e2e`. Dependencies: goconfig v1.7.0, fluxlog v0.3.2, zerolog; the library via `replace ../..`. Library code, API, wire and defaults unchanged.

**Finding:** under load, Responses and server-pushed Requests share one connection's outgoing queue. A handler that drops a Response on `ErrQueueFull` leaves the peer waiting for its request timeout; without retry the e2e test failed 5/10 runs. Both handlers now retry `SendResponse` on backpressure for up to 1 s (documented in the example README).

**Evidence:** `go test -race -count=10 ./internal/e2e` and `-count=30` PASS; manual run of two servers plus the fleet: about 240k Requests/s from two senders and 140k/s server push on loopback, 0 failures (advisory, not a benchmark). Not part of `make ci` (separate module with third-party dependencies).

## 99. Release v1.2.0 authorized — squash-merge and annotated tag (2026-12-13)

**Owner instruction:** "آره مرج کن. ورژن بزن و بعد تگ بزن" after PR #70 (cluster examples). PR #70 was squash-merged as `383ebfa`.

**Version:** `v1.2.0`. The Server API change of §96 is breaking, but §97 keeps the module path without `/v2`, and Go allows `v2.0.0`+ tags only with a `/v2` path, so the next tag is a v1 minor. The release notes state the break explicitly.

**Scope:** bump `VERSION`, finalize `CHANGELOG.md`, README/STATUS, `docs/releases/RELEASE_V1.2.0_NOTES.md`, example `go.mod` requirements; PR from `release/v1.2.0`, local `make ci` on the PR head, squash-merge, then an annotated tag `v1.2.0` on the merge commit, pushed and verified on origin.

**Unchanged:** `v1.1.0`, `v1.0.1`, `v1.0.0`, `v1.0.0-rc.1` are not moved or deleted. No SLA/baseline; Performance Gate stays DISABLED; Phase Q packages stay OPEN.


## 100. Overload handling and connection fencing (2026-12-20)

Owner requested the reviewed neta-go improvements and a single branch, with no legacy Server API requirement. Base: `ee3db60` (alavi on top of v1.2.0). Keep overload rejection opt-in and bounded. Reserve 0xFE for a bodyless transport refusal, prohibit application emission, and expose counters on both roles. Retain the SystemID server API; provide a connection-specific operation for work that must never follow a reconnect. No automatic retries, protocol negotiation changes, release authorization or performance claims.

## 101. Publish v1.3.0 and consolidate branches (2026-12-20)

Owner approved publishing the reviewed changes in §100, merging the alavi work into main, keeping only main after verification, and moving the downstream Go consumer to a release pin. Use the existing protected-branch PR, verify the resulting tree against the locally qualified head, then publish the annotated v1.3.0 tag. Earlier tags are immutable. No performance qualification or production activation is implied.

## 102. آغاز اجرای طرح Go-first از ردیف ۱۰۱ (2026-12-27)

**دستور صاحب پروژه:** «بریم سراغ فاز اول پیاده‌سازی نسخه جدید Go. از ردیف ۱۰۱ شروع کن و طبق برنامه مصوب پیش برو.»

تعویق اجرای D-079 در `DESIGN-DECISIONS.fa.md` پایان یافت. تصمیم‌های D-001 تا D-079 و `design/IMPLEMENTATION-PLAN.fa.md` قرارداد نسخهٔ جدید Go هستند؛ طراحی دوباره باز نمی‌شود. محدودهٔ این نوبت فاز ۱، ردیف‌های ۱۰۱ تا ۱۰۴ است: ثبت مرجع، آزمون مستقل پروتکل و صورت‌جلسهٔ استفادهٔ مجدد، پیش از تغییر هسته در فاز ۲.

مرجع `v1.3.0` در `4ac9974e6a55fb84804657ee181d6f4ab324aa2f` محفوظ است. آزمون محلی، نمونهٔ طلایی C++ و تبادل TCP با همتای مستقل جدا گزارش می‌شوند. نبود همتای زندهٔ پین‌شدهٔ C++ به معنی «بررسی نشده» است؛ موفقیت آزمون Go یا golden جای آن نیست. این مجوز شامل تغییر C++، انتشار، دست‌کاری تگ‌ها یا اجرای سنگین ارزیابی R5 در فاز ۶ نیست. Performance Gate همچنان DISABLED است.

## 103. آغاز فاز دوم Go-first (2026-12-27)

**دستور صاحب پروژه:** «شروع فاز دوم» و سپس درخواست ادامه پس از وقفهٔ ابزار.

فاز ۲ طبق ردیف‌های ۲۰۱ تا ۲۰۹ برنامهٔ مصوب آغاز می‌شود. در این گام زیرساخت داخلی تنظیمات اتصال، مالکیت Bind، انتشار نسل و قطع ساخته و آزموده می‌شود؛ هستهٔ قدیمی کپی یا به لایهٔ سازگاری تبدیل نمی‌شود. مرجع پین‌شده و آزمون‌های فاز ۱ محفوظ‌اند. پیاده‌سازی تازه ابتدا در `internal/gofirst` ساخته می‌شود؛ تا آماده‌شدن مسیر پیام و انتقال facade، بستهٔ عمومی ریشه همچنان مرجع قبلی است. موفقیت آزمون زیرساخت داخلی به معنی تکمیل ردیف‌های API عمومی، پذیرش پیام یا کل فاز دوم نیست. هر ردیف ناقص باز می‌ماند. این ترتیب اجرایی تصمیم‌های D-001 تا D-079 را عوض نمی‌کند و مجوز انتشار، تغییر تگ، تغییر C++ یا اجرای سنگین R5 نیست.

## 104. ادامهٔ فاز دوم تا آخرین ردیف و انتقال API مصوب (2026-12-28)

**دستور صاحب پروژه:** «ادامه بده و فاز دوم رو طبق برنامه مصوب پیش ببر تا آخرین تسکش»؛ پس از وقفه نیز درخواست ادامه دادند.

محدوده همان ردیف‌های ۲۰۱ تا ۲۰۹ و تصمیم‌های مصوب §102–103 است. برای پذیرش واقعی قاب، پاسخ نسل قدیمی، تنظیمات عمومی و رقابت پذیرش/تغییر نسل، مسیر پیام لازم و facade ریشه از `internal/core` به `internal/gofirst` منتقل می‌شود. مثال‌ها و مصرف‌کنندهٔ آزمون پروتکل با API مصوب تطبیق می‌یابند؛ API قدیمی با shim حفظ نمی‌شود. موتور قدیمی و مرجع `v1.3.0` برای مقایسه دست‌نخورده می‌مانند. مصرف‌کنندهٔ آزمون روی مرجع از شیء Git پین‌شدهٔ `173530436725db9142ad865ea782c316b92caa2f:test/phase1/protocol_test.go` خوانده می‌شود تا API جدید به مرجع تحمیل نشود.

وجود مسیرهای لازمِ پذیرش، Completion، Timer، Stop و Reconnect برای آزمون فاز ۲، به‌تنهایی تکمیل یا ارزیابی فازهای ۳ تا ۶ نیست. مهار/گزارش panic داخلی و تحویل OnInternalError هنوز پیاده‌سازی نشده است؛ فیلد عمومی آن نباید به‌عنوان قابلیت آماده معرفی شود. بستن هر ردیف فقط بر پایهٔ آزمون همان معیار و اثرانگشت ورودی‌های آزموده‌شده مجاز است. این ثبت، تصمیم طراحی تازه یا مجوز انتشار، PR، تغییر تگ/C++ یا اجرای سنگین نیست.

## 105. آغاز فاز سوم Go-first، ردیف‌های ۳۰۱ تا ۳۰۷ (2026-12-28)

**دستور صاحب پروژه:** «فاز سوم رو از ردیف ۳۰۱ تا 307طبق برنامه مصوب شروع کن».

ادامه بر پایهٔ فاز دومِ کامیت و پوش‌شده در `3d88fe9febbaba0e399e64d96c6ec8d75c21a177` است. محدوده همان هفت ردیف ظرفیت و انتقال در برنامهٔ مصوب و تصمیم‌های مرتبط است: سقف دو سطح و بازگشت اعتبار، Busy مستقل/محدود، اولویت کنترل‌ها، خطا و مهلت مطلق نوشتن، معنای محلی پیام یک‌طرفه، ازدحام صرفاً بایتی و توافق صریح Busy برای هر همتا. آزمون‌های کنترل‌شده و اصلاح کد در همین دامنه مجازند؛ هر ردیف فقط با شواهد کامل خودش بسته شود. طراحی، wire و پیش‌فرض‌ها بدون تصمیم تازه عوض نمی‌شوند. این دستور شامل کامیت/پوش خودکار، PR/انتشار، تغییر تگ/C++، آزمون سنگین R5 یا تکمیل خودکار فازهای بعد نیست؛ Performance Gate خاموش می‌ماند.

**مجوز ذخیرهٔ کار در ادامهٔ همین فاز (2026-12-28):** پس از وقفهٔ ابزار، صاحب پروژه دستور «همه اطلاعات مورد نیاز خودت رو ثبت و پوش کن» دادند. کامیت و پوش کار جاری فاز ۳ شامل کد/آزمون‌ها و یادداشت‌های ادامه به شاخهٔ کاری مجاز است؛ وضعیت WIP و بازبودن ۳۰۱ تا ۳۰۷ باید صریح حفظ شود. این مجوز به معنی تأیید آزمون‌های اجرا‌نشده، پایان فاز سوم، PR/انتشار، تغییر تگ/C++ یا اجرای سنگین نیست.

## 106. آغاز فاز چهارم Go-first، ردیف‌های ۴۰۱ تا ۴۲۵ (2026-12-28)

**دستور صاحب پروژه:** «فاز چهارم رو از ردیف ۴۰۱ تا 425طبق برنامه مصوب شروع کن».

ادامه از شاخهٔ پاک و همگام در `665dcdc3f582fdcf1c8b2531f5da03f40492b22b`، پس از پذیرش محلی فاز ۳ است. محدوده ردیف‌های ۴۰۱ تا ۴۲۵ و تصمیم‌های مصوب مرتبط در برنامه است: رقابت نتیجه/لغو/مهلت، گروه‌های Worker و اعتبار Async، سقف پاسخ و Sequence، Reply/Token و عمر حافظه، کپی و مالکیت بافر، مسئولیت panic برنامه و مهار panic داخلی، علت خطا و ترتیب OnBound. اصلاح کد در همین دامنه و آزمون‌های کنترل‌شده مجازند؛ معیارهای وابستهٔ فاز ۵ با حضور زیرساخت لازم خودکار بسته نمی‌شوند. طراحی، wire و پیش‌فرض‌ها بدون تصمیم تازه تغییر نمی‌کنند. هر ردیف تا تکمیل شواهد خودش باز می‌ماند. این دستور شامل کامیت/پوش خودکار، PR/انتشار، تغییر تگ/C++، اجرای سنگین R5 یا تکمیل خودکار فازهای بعد نیست؛ Performance Gate خاموش می‌ماند.


**ادامهٔ همین مجوز (2026-12-28):** صاحب پروژه دستور «می خوام neta رو ادامه بدی. فاز چهارم رو طبق برنامه مصوب ادامه بده» دادند. WIP ذخیره‌شده در `fc49273a9af043dc98738d407617dc9a6f28fa59` مبنای ادامه شد. اصلاح producer/report/Stop و مرزهای امن Bind و ثبت پذیرش محلی۴۰۱تا۴۲۵ در همین دامنه انجام شد؛ تصمیم طراحی تازه یا تغییر wire/API/پیش‌فرض وجود ندارد. ۳۱ردیف فاز۵و۶ همچنان باز است. مجوز جدید کامیت/پوش، PR/انتشار، تغییر تگ/C++ یا اجرای سنگین صادر نشد.


## 107. آغاز فاز پنجم Go-first، ردیف‌های ۵۰۱ تا ۵۲۷ (2026-12-28)

**دستور صاحب پروژه:** «فاز پنجم رو از ردیف ۵۰۱ تا ۵۲۷ طبق برنامه مصوب شروع کن».

محدوده همان۲۷معیار توقف، بازیابی، انتظار Callback، دامنهٔ مهار خطای داخلی و تصمیم‌های مصوب مرتبط است. اصلاح کد و آزمون‌های کنترل‌شده در این دامنه مجازند؛ مجوز کامیت/پوش یا شروع خودکار فاز۶/انتشار و اجرای سنگین نیست. هر ردیف فقط پس از تکمیل معیار خودش و شواهد ثابت بسته شود.


**پذیرش محلی همین فاز (2026-12-28):** ردیف‌های۵۰۱تا۵۲۷ با [شواهد نهایی](archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE5_2026-12-28.md) روی ورودی‌های ثابت بسته شدند؛ همهٔ فرمان‌ها/هش‌ها و حدود تزریق خطای داخلی ثبت شده‌اند. چهار ردیف فاز۶ باز است. این پذیرش مجوز کامیت/پوش، اجرای سنگین/R5 یا انتشار نیست.


## 108. آغاز فاز ششم Go-first، ردیف‌های۶۰۱تا۶۰۴ (2026-12-28)

**دستور صاحب پروژه:** «فاز ششم رو از ردیف۶۰۱تا۶۰۴ طبق برنامه مصوب شروع کن».

این دستور مجوز اجرای معیارهای همین فاز، از جمله اجرای بار و دوام مطابق D-078 پس از احراز محیط واقعی، است. دوباره اجازهٔ صرفاً اجرای سنگین پرسیده نمی‌شود. اطلاعات/دسترسی آزمایشگاه دومیزبانی و زمان‌سنجی هنوز فراهم نیست؛ محیط تک‌میزبان یا bridge مجازی جایگزین محیط مصوب نمی‌شود.۶۰۱ و آماده‌سازی گزارش۶۰۴ مستقل پیش می‌روند. اجازهٔ کامیت/پوش، PR/انتشار، تغییر تگ یا C++ صادر نشده است؛ تصمیم انتشار۶۰۴ با صاحب پروژه است.


**ادامهٔ همین فاز (2026-12-28):** صاحب پروژه گفتند «ادامه بده کار رو».۶۰۱ با [شواهد نامزد](archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE6_2026-12-28.md) پذیرفتهٔ محلی شد. برنامهٔ۷۵اجرا، کنترل محیط و قواعد حساب/داوری synthetic آماده‌اند؛۶۰۲/۶۰۳ اجرا نشده و محیط/clock/مولد و raw recorder بازند.۶۰۴ گزارش مهاجرت/بازگشت دارد و پیشنهاد فنی HOLD است؛ تصمیم مستقل صاحب پروژه ثبت نشده است. هیچ‌یک از این‌ها مجوز انتشار/کامیت/پوش یا پذیرش کارایی نیست.


## 109. ذخیره و پوش کار فازهای۴تا۶ و اطلاعات ادامه (2026-12-28)

**دستور صاحب پروژه:** «همه چیز رو کامیت و پوش کن از جمله اطلاعات خودت رو».

ثبت همهٔ تغییرات جاری پروژه و اطلاعات ادامه و پوش به `origin/docs/go-first-design-20261223` مجاز شد. مبنای محلی و ریموت پیش از عملیات `fc49273a9af043dc98738d407617dc9a6f28fa59` است. [تحویل جاری](HANDOFF.md) مرز پذیرش، فرمان‌ها و هش شواهد را نگه می‌دارد؛ artifacts حجیم طبق تنظیم پروژه محلی و ignored می‌مانند. پذیرش فاز۴/۵ و۶۰۱ محلی است؛۶۰۲/۶۰۳ NOT_RUN،۶۰۴ آمادهٔ تصمیم با پیشنهاد HOLD، Performance Gate خاموش و C++ زنده NOT_CHECKED است. این مجوز PR/merge، تگ یا انتشار را شامل نمی‌شود. نتیجه و SHA پوش از Git بررسی شود؛ این ورودی پیش از عملیات نوشته شده است.

## 110. تکمیل ابزار بار و ثبت خام R5، بدون اجرای اصلی (2026-12-28)

**دستور صاحب پروژه:** «مولد بار و ثبت‌کننده رو کامل کن و با تست‌های محلی بررسی‌شون کن. اجرای اصلی R5 رو بعد از آماده شدن آزمایشگاه انجام می‌دیم.»

پیاده‌سازی ابزار مستقل حلقه‌باز، ثبت‌کنندهٔ bounded، تطبیق خام و endpointهای مرجع/نامزد و آزمون‌های محلی در چارچوب D-078 مجاز است. این کار API، wire، پیش‌فرض‌ها یا موتور تولیدی کتابخانه را تغییر نمی‌دهد. آزمون‌های deterministic و TCP محدود محلی شاهد صحت ابزارند، نه صلاحیت مولد در آزمایشگاه یا نتیجهٔ R5. اجرای۷۵آزمون، صلاحیت۱۲۰هزار روی محیط مرجع و دوام دوساعته در این نوبت انجام نمی‌شوند.۶۰۲/۶۰۳ تا شواهد محیط/ساعت و اجرای واقعی باز و NOT_RUN می‌مانند. کامیت/پوش، PR/انتشار، تغییر تگ یا فعال‌سازی Performance Gate مجاز نشده‌اند.

**ثبت صحت محلی همین دامنه:** [گزارش ابزار](archive/rev-2026-12/NETA_GO_R5_TOOLING_2026-12-28.md) روی۲۴۳ورودی ثابت بالای `93e8c1d0686696a28f1d89e68edf30d244d714bb`،۳۹Go اصلی/۵۷برگ، race/shuffle×20،۵۳Python، make ci و۷smoke کوچک را ثبت می‌کند. dry۲۵۰ms بدون افت ثبت بود ولی P99 تزریق۴٫۵۴۷ms از۱۰۰µs بیشتر بود؛ صلاحیت مولد پذیرفته نشده است. این شاهد فقط تکمیل/صحت محلی ابزار است؛ اجرای اصلی/دوام معوق و۶۰۲/۶۰۳ باز می‌مانند.

## 111. کامیت و پوش ابزار R5 و اطلاعات ادامه (2026-12-28)

**دستور صاحب پروژه:** «همه چیز رو همراه اطلاعات ادامه کامیت و پوش کن».

کامیت همهٔ تغییرات جاری ابزار R5، آزمون‌ها، راهنما، گزارش شواهد، tracker/handoff و خلاصه‌های پروژه و پوش فقط به شاخهٔ جاری `origin/docs/go-first-design-20261223` مجاز شد. HEAD محلی و ref زندهٔ ریموت پیش از عملیات هر دو `93e8c1d0686696a28f1d89e68edf30d244d714bb` بودند. همهٔ۲۴۳ورودی آزموده‌شده و هش۲۱مرحلهٔ موفق دوباره راستی‌آزمایی شدند؛ کد نسبت به ثبت-v2 تغییر نکرده است. artifacts حجیم و ignored محلی می‌مانند؛ فرمان‌ها، هش‌ها و اطلاعات ادامه در [گزارش ابزار](archive/rev-2026-12/NETA_GO_R5_TOOLING_2026-12-28.md) و [تحویل](HANDOFF.md) ثبت می‌شوند. این یادداشت پیش از عملیات نوشته شده و نتیجه/شناسهٔ نهایی باید از Git بررسی شود. اجرای اصلی/دوام همچنان معوق، صلاحیت مولد احرازنشده، GF-602/603 باز و GF-604 HOLD است. مجوز حاضر PR/merge، تگ، انتشار، فعال‌سازی Performance Gate یا کامیت/پوش خودکار آینده را شامل نمی‌شود.

## 112. ارزیابی روی میزبان فعلی، تعویق ۱۰Gb/s و اصلاح مولد (2026-12-28)

**دستور صاحب پروژه:** «این رو بر روی همین سیستم فعلی انجام بده و نتایج اون رو ثبت کن. اجرای 10gb رو بذار توی backlog» و «شروع کن، علت تأخیر مولد رو پیدا و اصلاح کن».

علت‌یابی/اصلاح ابزار مولد و اجرای ارزیابی روی همین سیستم مجاز است؛ الزام فراهم‌شدن آزمایشگاه دومیزبانی دیگر مانع اجرای محلی نیست. نتایج با دامنهٔ صریح `R5-LOCAL` ثبت می‌شوند، نه شاهد معادل لینک/میزبان/ساعت D-078. اجرای دومیزبانی۱۰Gb/s به backlog منتقل می‌شود. هیچ مدت یا تعداد تکرار مصوب بی‌سروصدا کاهش نمی‌یابد؛ smoke و probe کوتاه از اجرای کامل جدا گزارش می‌شوند. پیش از اجرای کامل، ظرفیت دیسک/حافظه و صلاحیت مولد با اندازه‌گیری کنترل می‌شوند؛ محدودیت واقعی یا شکست ابزار نتیجهٔ OPEN/INCONCLUSIVE/NOT_RUN را حفظ می‌کند، نه PASS ساختگی. مجوز حاضر تنظیم سیستم/بستن برنامه‌های دیگر، API/wire/موتور تولیدی، کامیت/پوش، PR/merge، انتشار یا فعال‌سازی Performance Gate را شامل نمی‌شود.

## 113. علت‌یابی محدودیت TCP روی میزبان فعلی (2026-12-28)

**دستور صاحب پروژه:** «بررسی علت TCP» در پاسخ به پیشنهاد بررسی علت محدودیت نامزد زیر بار TCP.

دامنهٔ این ادامه، تشخیص و پروفایل کنترل‌شدهٔ ابزار/نامزد/مرجع، تطبیق با مسیر کد و ثبت نتیجه/حدود اطمینان است؛ نه اعمال خودکار اصلاح runtime. آزمایش‌های پروفایل‌دار و پیکربندی‌های تشخیصی، پذیرش کارایی یا جایگزین شکست‌های قبلی نیستند. instrumentation موقت در artifacts و Go test overlay می‌تواند مسیر فعلی CLI را بدون ویرایش کد تولیدی اجرا کند. هیچ مجوز تغییر عمومی API/wire/default/runtime، تنظیم OS، توقف برنامهٔ دیگران، کامیت/پوش، PR/انتشار یا فعال‌سازی Gate صادر نشده است.

## 114. اصلاح timer و اعلان مشترک runtime با حفظ قراردادها (2026-12-28)

**دستور صاحب پروژه:** «شروع اصلاح» در پاسخ به پیشنهاد «اصلاح timer و اعلان مشترک را شروع کنم؟» و گزارش §113.

اصلاح داخلی `internal/gofirst` برای این دو گلوگاه مجاز شد: نگهداری deadlineهای pending در heap شاخص‌دار و محدود به درخواست‌های پذیرفته‌شده، بیدارباش اختصاصیِ coalesced برای writer/timer هر نشست و گروه‌های worker، و جداکردن اعلان عمومی lifecycle/quiescence از readiness پیام. اعلان توقف قطعی از لغو Context آغاز graceful Stop جدا می‌ماند؛ مشاهده‌گرهای عمومی با نسل lazy و بدون lost wake حفظ می‌شوند. مهلت واقعی/لغو، دقیقاً یک settlement، عمر اعتبار پاسخ/بافر، Stop/WaitCallbacks مستقل، نسل اتصال و مرزهای D-041 باید با regression/race تأیید شوند. API/wire/defaultها و سقف‌های ظرفیت، semantics Busy و موتور مرجع تغییر نمی‌کنند؛ اصلاح scratch/discard و batching نویسنده جزو این شروع نیستند. شواهد قبل و شکست‌ها حفظ و صحت/پروفایل/اجرای محلی پس از اصلاح جدا ثبت می‌شوند؛ هیچ قبولی کارایی پیشاپیش وجود ندارد. این مجوز، کامیت/پوش، PR/merge، انتشار، تغییر تگ، OS tuning، تکمیل مصنوعی R5 یا فعال‌سازی Gate را شامل نمی‌شود.

## 115. کامیت و پوش همهٔ کار جاری R5 و اطلاعات ادامه (2026-12-28)

**دستور صاحب پروژه:** «همه رو کامیت و پوش کن».

ثبت همهٔ تغییرات فعلی مخزن، شامل اصلاح مولد/ساعت مشترک و ابزار، اصلاح داخلی timer/readiness تحت §114، آزمون‌ها، سه گزارش R5-LOCAL/TCP-DIAGNOSIS/TCP-FIX و اطلاعات ادامه، و پوش فقط به شاخهٔ جاری `origin/docs/go-first-design-20261223` مجاز شد. HEAD محلی و ref زندهٔ ریموت پیش از عملیات هر دو `0396539e3fb8da47c8b18e4d1c28633b1fd6d307` هستند.۲۵۴ورودی ساخت/آزمون با شواهد نهایی برابرند؛ اثرانگشت `9533ea67f7603953dfea97d26b4219a500b52719dfad3decba1e6ab07efe9361` و ledger نهایی `d074b2ce79f0aca7ba8ff553f31d9d378536af087c49414bf021d12567b72504` دوباره تطبیق داده شدند. هش۲۴log موفق صحت کنترل شد؛ make ci و آزمون‌ها این نوبت دوباره اجرا نشدند، چون ورودی‌ها تغییر نکرده‌اند. artifacts، raw/profile و باینری‌ها ignored و محلی می‌مانند؛ هیچ فایل ignored به زور اضافه نمی‌شود. گزارش‌ها و HANDOFF فرمان‌ها، نتایج، شکست‌ها و حدود شواهد را نگه می‌دارند. دو همگام‌سازی محتوایی راهنمای `.claude` که قبلاً با محدودیت مجوز روبه‌رو شدند، با این درخواست ذخیره/پوش دوباره اجرا نمی‌شوند؛ فقط محتوای موجود آن‌ها ثبت می‌شود. این یادداشت پیش از عملیات نوشته شده و SHA/نتیجهٔ نهایی باید از Git بررسی شود. مجوز حاضر، پذیرش R5، PR/merge، تگ، انتشار، تغییر default/OS یا مجوز دائمی کامیت/پوش آینده نیست؛ GF-602/603 کامل OPEN،۱۰Gb/s BACKLOG،GF-604 HOLD و Performance Gate DISABLED می‌مانند.

## 116. کامیت و پوش همگام‌سازی وضعیت برنامهٔ اجرا (2026-12-29)

**دستور صاحب پروژه:** «این تغییرات رو هم کامیت و پوش کن».

ثبت تغییرات مستنداتی `design/IMPLEMENTATION-PLAN.fa.md`، TASKS و HANDOFF همراه همین ثبت مجوز، و پوش فقط به شاخهٔ جاری `origin/docs/go-first-design-20261223` مجاز شد. مبنای محلی و ref زندهٔ ریموت پیش از عملیات، هر دو `6f68b9b668e50373e2584de62ae3674ef9575a8e` بودند. برابری متن و checkbox هر۷۶معیار اجرایی با HEAD، سلامت پیوندهای نسبی و `git diff --check` تأیید شد؛ تنها۶۰۲/۶۰۳/۶۰۴ تیک‌نخورده‌اند. تغییر کد/آزمون یا اجرای تست تازه‌ای وجود ندارد. این یادداشت پیش از عملیات است؛ نتیجه و SHA نهایی از Git بررسی شود. مجوز حاضر، تغییر معیارهای پذیرش، بستن R5، PR/merge، تگ، انتشار یا کامیت/پوش خودکار آینده نیست؛ وضعیت‌های OPEN/BACKLOG/HOLD و Performance Gate DISABLED ثابت‌اند.

## 117. علت‌یابی خطای Reply در حالت تک‌نشست پس از اصلاح timer (2026-12-29)

**دستور صاحب پروژه:** «شروع کن» در پاسخ به پیشنهاد «علت‌یابی شکست ارسال پاسخ در حالت تک‌نشست را شروع کنم؟».

تشخیص محدود T/۱ روی میزبان فعلی با حفظ شواهد قبل، ابزارگذاری موقت Go overlay، ثبت bounded نوع خطای Reply و snapshot ظرفیت در نقطهٔ رد، کنترل‌های CLI اصلی و probeهای صریح کوتاه مجاز شد. snapshot زیر قفل‌های موجود فقط برای مشاهده است؛ هیچ retry، تغییر نتیجه، افزایش صف/credit، اصلاح writer/batching، تغییر timeout یا ویرایش منطق تولیدی/API/wire/default مجاز نشده است. دادهٔ علت در اجرای جدید، جای علت ثبت‌نشدهٔ۶۷ReplyError قبلی جعل نمی‌شود؛ نمونه‌های بدون Handler نیز صرفاً با شمارندهٔ BusyDropped هویت‌یابی قطعی نمی‌شوند. نتیجه با SHA، فرمان، hash، شمارش و محدودیت سربار instrumentation ثبت می‌شود، نه qualification یا جایگزین ماتریس/دوام کامل. مبنا `b0562cf242ba97250d2d3bb00f26ae875574cda0` است. این مجوز کامیت/پوش، PR/merge، تگ، انتشار، OS tuning، توقف برنامهٔ دیگران یا فعال‌سازی Gate را شامل نمی‌شود.

**ثبت نتیجهٔ همین دامنه:** [بررسی محدود](archive/rev-2026-12/NETA_GO_R5_T1_REPLY_DIAGNOSIS_2026-12-29.md) با۸capture/۱۶فرایند و اعتبارسنجی حسگر تمام شد، اما ReplyError طبیعی بازتولید نشد و علت تاریخی INCONCLUSIVE/باز است. آزمون ظرفیت کنترل‌شده، دلیل قطعی خطای تاریخی نیست. هیچ fix تولیدی یا مجوز تازه صادر نشده؛ ledger=`fd39833bc2a951b48bf512ba4bd6342ebed335dd0270e4552d8b7e23c4ce8789` و۲۵۴ورودی محصول برابر قبلند.

## 118. علت‌یابی رد مستقیم درخواست‌ها (2026-12-29)

**دستور صاحب پروژه:** «تشخیص رد درخواست» در پاسخ به پیشنهاد بررسی علت رد مستقیم درخواست‌ها.

دامنه، تشخیص و ثبت شواهد است، نه اعمال fix: Go overlay موقت و bounded برای مشاهدهٔ شرط‌های خروجی/Pending/ResponseBytes/AsyncSlots در همان نقطهٔ رد، تفکیک گروه اولِ بازگردانندهٔ خطا از همهٔ سقف‌های هم‌زمان، ثبت نوع خطای برگشتی API و تطبیق با raw. شمارندهٔ کامل و نمونهٔ محدودِ جدا برای warmup/measurement، آزمون حسگر و probeهای صریح کوتاه با کنترل CLI اصلی مجازند؛ T/۱ هدف اصلی و بار کمتر/چندنشست کنترل تشخیصی‌اند. مشاهده زیر قفل‌های موجود، بدون تغییر نتیجه، retry، سقف/credit، API/wire/default/runtime واقعی یا writer/batching است. سهم علت در اجرای ابزارگذاری‌شده شاهد همان اجراست؛ علت ثبت‌نشدهٔ ردهای قدیمی یا علت قطعی خطاهای Reply قبلی ساخته نمی‌شود. مبنا HEAD=`b0562cf242ba97250d2d3bb00f26ae875574cda0` همراه مستندات بررسی Replyِ کامیت‌نشده و محفوظ است. مجوز حاضر کامیت/پوش، PR/merge، تگ، انتشار، OS tuning، توقف برنامهٔ دیگران یا فعال‌سازی Gate را شامل نمی‌شود.

**ثبت نتیجه:** [گزارش تشخیص پذیرش](archive/rev-2026-12/NETA_GO_R5_ADMISSION_DIAGNOSIS_2026-12-29.md) با۸capture/۱۶فرایند، مشاهدهٔ تمام۱۰۶۹۷۴۷رد ابزارگذاری‌شده و۵۱۲۰تطبیق هویتی کامل شد. علت فوری در T عمدتاً پنجرهٔ Pending/Async نشست و در P/M اعتبار پاسخ نشست است؛ نقش انحصاری یک جزء در کندی تخلیه اثبات نشده و fix مجاز/اعمال نشده است.۹۱Timeout/ReplyError تازه نیز حفظ و علت Reply نامشخص است.۲۵۴ورودی برابر قبل؛ ledger=`d370a4abc3736e314c1fe2a75f25b67cc06ab25cfaaf3999134d5563242e73e9`؛ هیچ وضعیت پذیرش R5 یا مجوز کامیت/پوش تغییر نکرد.

## 119. ردیابی زمان های مسیر تک نشست (2026-12-29)

**دستور صاحب پروژه:** «آره» در پاسخ به پیشنهاد ردیابی دقیق تر گلوگاه تخلیهٔ مسیر تک نشست.

تشخیص محدود ادامه می یابد: Go overlay موقت با انتخاب قطعی و کم تراکم درخواست ها، ثبت bounded زمان ورود/قفل/پذیرش/writer/دریافت پاسخ/result/completion/آزادسازی اسلات و مراحل peer؛ کنترل CLI اصلی، باینری همسان با tracing خاموش، تراکم کمتر و source-only برای سنجش اثر مشاهده. مدت/نرخ/دامنهٔ کوتاه صریح و تحلیل سنگین پس از بار است. جدول sequence محدود به یک اتصال و پنجرهٔ همین probe، بدون تغییر layout ساختارها، payload، نتیجه، ترتیب اصلی قفل/IO/callback، سقف/credit یا منطق تولیدی است. زمان اضافهٔ Go monotonic فقط داخل همان فرایند تفریق می شود؛ raw استاندارد همچنان ساعت مشترک معتبر خود را دارد و clock domain ها مخلوط نمی شوند. ثبت نوع خطای Reply در رخداد جدید، برای جداکردن failure از trace موفق مجاز است، نه جعل علت قدیمی. censoring، انتخاب نمونه، سربار، هم پوشانی IO و scheduler و ردهای قبلی محفوظ می مانند؛ trace موفق معیار one-way/SLA نیست. مبنا `b0562cf242ba97250d2d3bb00f26ae875574cda0` با همهٔ کار قبلی محفوظ است. هیچ fix runtime/API/wire/default/صف/timeout/retry/batching، OS tuning، توقف برنامهٔ دیگران، کامیت/پوش/PR/merge/تگ/انتشار یا فعال سازی Gate مجاز نشده است.

**ثبت نتیجه:** [گزارش مراحل](archive/rev-2026-12/NETA_GO_R5_T1_STAGE_TRACE_2026-12-29.md) با۸main،کنترل های بدون trace/کم تراکم/source-only،آزمون race وsmoke واقعی کامل شد؛ تشخیص DONE_LOCAL_TRACE_EVIDENCE است، نه fix. در نمونه های موفقmeasurement صد‌هزار/ثانیه،عمر اسلات میانگین۵٫۷۱تا۷٫۸۹ms و۹۷٫۸۰تا۹۸٫۳۹٪مجموع آن writer→response-dispatch بود؛ تقریباً همه پیش از آغاز حلقهٔ header پاسخ در مبدأ، نه callback میانگین۰٫۶تا۰٫۷µs. raw مشترک مستقل،Reply-return→Completion حدود۵٫۵۷تا۷٫۷۶ms را نشان داد. محل غالب به مسیر برگشت/تخلیه reader وIO محدود شد، نه تأخیر خالص شبکه یا علت انحصاری یک قفل.۲۲۲ReplyError جدید دقیقاًErrCapacity باصف خروجی نشست۲۵۶/۲۵۶،mask1 وTimeout همان شناسه ها بودند؛ نوع تاریخی بازسازی نشده و۸۹Timeout بدون Handler درکنترل native-off کلاس جداست. تمام۸main REJECT_HEALTH؛ بار۵۰هزار فقط شرط تزریق محلی را گذراند و۲۹۴۹رد دارد. main+smoke v2:۱۸فرایندexit=0،۱۸۰۱۴۲۸۴رخداد بدون افت/خطای recorder و۱۷۱فایل تأییدشده،ledger=`eb8277c2dc90be42a6607e8dbcc125c408cd249fa7d29ea75fa7d003c4a83a88`.۲۵۴ورودی محصول وlayout ثابت اند؛ کد تولیدی یا مجوز جدید اصلاح/کامیت/پوش تغییر نکرده،make ci کامل دوباره اجرا نشده،GF-602/603 کاملOPEN،۱۰Gb/s BACKLOG،GF-604 HOLD وGate DISABLED می مانند.

## 120. اصلاح محدود مسیر خواندن و IO تک نشست (2026-12-29)

**دستور صاحب پروژه:** «اصلاح مسیر IO» در پاسخ به پیشنهاد شروع بهینه سازی محدود مسیر خواندن و IO پس از تشخیص §119.

اصلاح خصوصی reader در `internal/gofirst` با بافر ثابت۴KiB برای هر reader فعال مجاز است؛ سقف تجمیعی آن تابع تعداد اتصال های کراندار مالک است و بافر فقط تا پایان reader زنده می ماند. این حافظهٔ ثابتِ انتقال، صف پیام تازه یا افزایش بودجهٔ Application/Response نیست. header همچنان قبل از پذیرش/تخصیص بدنه اعتبارسنجی می شود، هر payload تحویلی مستقل می ماند و فرصت/credit طبق قرارداد قبلی آزاد می شود. زمان اولین خواندن بایت های پیش خوانده حفظ می شود تا مهلت مطلق مونتاژِ قاب ناقص بعدی با مصرف دیرتر بافر تمدید نشود. writer/batching،مرزهای internalIO وD-041،API/wire/default/سقف صف ها/timeout/Busy/SendState/retry تغییر نمی کنند. آزمون های وابسته به تعداد/اندازهٔ Read باید به مانع واقعی پردازش/رزرو متکی شوند، نه فرض syscall سابق.

مبنا HEAD=`b0562cf242ba97250d2d3bb00f26ae875574cda0` با همهٔ مستندات کامیت نشدهٔ قبل محفوظ است؛۲۵۴ورودی قبل از تغییر با snapshot قبلی برابر و باینری مقایسه دوباره ساخته شد (SHA=`a673adac9819bc82a861cf1e5a945a815f14b29dee4901c6a2b80e61b1e25e45`). آزمون framing/پیش خوانی/deadline/مالکیت/EOF واعتبارها،race ودروازهٔ کامل محلی،سپس probeهای کوتاه before/after همسان و ثبت تمام ردها/Busy/Timeout و سربار مجازند؛ تحلیل سنگین پس از بار است. این مجوز اجرای ماتریس/دوام کامل یا پذیرش عددی R5 نیست. هیچ کامیت/پوش/PR/merge/تگ/انتشار،OS tuning،توقف برنامهٔ دیگران یا فعال سازی Gate مجاز نشده است. GF-602/603 کاملOPEN،۱۰Gb/s BACKLOG وGF-604 HOLD می مانند.

**الزام حفظ قرارداد در مسیر سریع تر:** unit کامل گذشت، ولی در race/shuffle×20 اولیه،یک تکرار `TestPhase4ConcurrencyCompletionOverlap` در انتظار دوCallback معطل ماند؛ log وsnapshot/binary اولیه محفوظ اند. بررسی source و بازبینی مستقل، race قبلیِ handoff را تأیید کرد: بین برداشت ready و ثبت running،کار دوم می تواند ready شود،اما رشد Worker پس از claim به دلیل ready بودن قبلی دوباره سنجیده نشود. بررسی demand پس از claim موفق در هر دو گروه Completion/Application،با همان سقف ها وبدون تغییر حسابداری/ترتیب برداشت/اجرای inline،اصلاح حداقلی لازم برای حفظ قرارداد هم زمانی در همین مسیر است؛ آزمون deterministic این پنجره و شکست آن روی dispatcher مبنا باید ثبت شود. این تغییر طرح یا سقف تازهٔ Worker،رفع کور شکست تست یا تغییر D-041 نیست.

**ثبت نتیجه:** [گزارش اصلاح IO](archive/rev-2026-12/NETA_GO_R5_IO_FIX_2026-12-29.md). زیرکار محدود reader وحفظ قراردادهایش DONE_LOCAL_IO_FIX_EVIDENCE است؛بافر۴KiB باdeadline اززمانfill و بازسنجی حداقلی demand پس ازclaim درهر دوگروه پیاده و آزموده شد. هر دوregression handoff رویdispatcher مبنا شکست وfixed زیرrace×100 موفق بود؛شکست race نخست محفوظ است. نهاییgofirst۱۷۱اصلی/۸۹۱برگ،سه بستهrace/shuffle×20 با۳۹۴۰اصلی/۱۸۹۲۰برگ و۱Example بدونfail/skip،make ci،۶۶Python،ابزارrace وcluster-race موفق؛skipهای صریح سایرگیت ها درگزارش اند.۱۴main+smoke،۳۰فرایندexit=0،۳۵۰۱۹۴۵۵رخداد بدونافت/خطای recorder،۲۶۲فایل تأییدشده وledger=`d2c03082010460403668c54da7826d0aa047d34be237a950066e4904e6d9a2e9`؛union۲۶۹ورودی بااثر`8b4b98dcdaecbf2aa8019a14883ab4947bcc2978a105cb3afa227f0bb72da9aa` ثابت است. موفق هایدوT1 بدونپروفایل از۲۹۷۰۰۱/۳۳۵۹۷۴ به۴۸۷۲۵۰/۴۹۶۸۳۶ وReply-return→Completion میانگین موفق ها از۷٫۳۸تا۸٫۳۹ms به۰٫۲۳۵تا۰٫۲۴۵ms رسید. اما همانجفت پس۱۵۶۴۴رد/۲۷۰Timeout،CPU پس۴۷Busy/۲۵۶Timeout وwarmup پس-T10 دارای۲۲۴۵Busy است. هر۱۴main تزریقNOT_QUALIFIED؛۱۲موردREJECT_HEALTH ودوT10 فقطدرmeasurement بدونشکست وroot INCONCLUSIVE اند.۶۶۸ReplyError تازه باTimeout همانشناسه تطبیق یافت،ولی نوع/snapshot تازه ثبت نشده وعلت تاریخی بازسازی نشده است. API/wire/default/سقف/credit/timeout/retry/writer/D-041 ثابت اند؛هیچ پذیرش R5،مجوز تغییر بعدی writer،کامیت/پوش/PR/merge/تگ/انتشار یاOS tuning صادر/اعمال نشده است. GF-602/603 کاملOPEN،۱۰Gb/s BACKLOG،GF-604 HOLD وGate DISABLED می مانند.

## 121. تشخیص محدود writer و خطاهای Reply پس از اصلاح IO (2026-12-29)

**دستور صاحب پروژه:** «تشخیص writer» در پاسخ به پیشنهاد بررسی فشار باقی‌ماندهٔ writer پس از §120.

این مجوز صرفاً تشخیص است: مشاهدهٔ موقت و کراندار با overlay در `artifacts/` برای نوع خطای Reply، snapshot دقیق ظرفیت هنگام رد، زمان اقامت در صف، انتخاب قاب، مرز internalIO، فراخوانی واقعی Write و آزادسازی اعتبار. کد تولیدی، layout اشیای runtime، API/wire/default/سقف‌ها/credit/timeout/Busy/retry/اولویت writer/batching و D-041 تغییر نمی‌کنند. کنترل CLI فعلی، native-off، نمونه‌برداری پراکنده و کنترل سربار، آزمون مثبت و race حسگر و probeهای کوتاه متوالی روی loopback مجازند؛ تحلیل سنگین پس از توقف بار انجام می‌شود. هیچ افزایش سقف یا اصلاح writer در این درخواست مجاز نشده است.

مبنا HEAD=`b0562cf242ba97250d2d3bb00f26ae875574cda0` همراه تمام تغییرات کامیت‌نشدهٔ §117–120 است؛ union۲۶۹ ورودی با اثر `8b4b98dcdaecbf2aa8019a14883ab4947bcc2978a105cb3afa227f0bb72da9aa` برابر و CLI فعلی با SHA=`afac351063cee7eba8767714b5deacf5bd0896703cc3d2695ee48d7e50b1c255` تأیید شد. timestamp اضافه فقط monotonic محلی همان فرایند است؛ تطبیق دو سوی raw طبق boot ID و time namespace مشترک انجام می‌شود، نه تفریق ساعت Go دو فرایند. captureهای قدیمی و خطاهای ثبت‌شده محفوظ‌اند؛ نوع ۶۶۸ خطای قبلی از رخداد جدید استنتاج نمی‌شود. نتیجه و محدودیت‌ها پس از اجرا ثبت خواهد شد.

هیچ کامیت/پوش/PR/merge/تگ/انتشار، OS tuning، بار شبکهٔ بیرونی، توقف برنامهٔ دیگران یا اجرای ماتریس/دوام کامل مجاز نشده است. GF-602/603 کامل OPEN،۱۰Gb/s BACKLOG،GF-604 HOLD و Performance Gate DISABLED می‌مانند.

**ثبت نتیجه:** [گزارش writer](archive/rev-2026-12/NETA_GO_R5_WRITER_DIAGNOSIS_2026-12-29.md)؛ زیرکار تشخیص DONE_LOCAL_WRITER_CAUSE_EVIDENCE، نه مجوز/اجرای اصلاح writer. 11 main متوالی و smoke،24فرایند exit0،29501126رخداد بدون افت/خطای recorder و237فایل با ledger=`bce2116d7a63a736d1aee8f60a1fc8cb54a9afba3905e29db28e722e8beebb7e` ثبت و مستقلاً بازهش شد. تمام269ورودی محصول ثابت و باینری‌های native/race از source overlay محفوظ bit-identical بازساخته شدند. 820خطای نوع‌دار تازه،205warmup+615measurement، همگی ErrCapacity با mask1 و صف قاب نشست256/256 و Timeout همان هویت‌اند. دو activity،318رد داخل bracket عادی Write و43بیرون آن، با سن سر صف1.041–2.007ms نشان دادند؛ kernel blocking یا یک mutex علت انحصاری اثبات نشد. هزینهٔ سرویس نمونه‌های موفق دو sparse مبدأ9.542/9.938µs و مقصد8.700/8.956µs است و bracket Write/CPU syscall.write بخش غالب خدمت writer؛ burst مستقل raw نیز ثبت شد. 666خطای کنترل تازه فاقد نوع و 668رخداد §120/67قدیمی همچنان از دادهٔ فاقد نوع بازسازی نشده‌اند. همه11مولد NOT_QUALIFIED؛ ده root REJECT_HEALTH و active-50k فقط INCONCLUSIVE. حسگر/مسیر واقعی/focused94اصلی و730برگ زیرrace وsmoke300درخواست موفق؛ make ci کامل دوباره اجرا نشد. هیچ production،layout،API/wire/default/سقف/credit/timeout/retry/batching/اولویت/D-041 تغییر نکرد و هیچ کامیت/پوش/انتشار یا OS tuning انجام نشد. parent Reply و GF-602/603 کامل OPEN،10Gb/s BACKLOG،GF-604 HOLD و Gate DISABLED می‌مانند.

## 122. اصلاح محدود سربار writer با حفظ انتخاب تک‌قابی (2026-12-29)

**دستور صاحب پروژه:** «اصلاح writer» پس از گزارش §121. اصلاح خصوصی writer و آزمون/مقایسهٔ کوتاه محلی مجاز است، نه افزایش سقف، retry یا تغییر قرارداد.

D-014 انتخاب کنترل در نخستین مرز قاب و D-016 امکان لغو قاب هنوز در صف را حفظ می‌کنند؛ پس قاب‌ها برای batching از پیش برداشته نمی‌شوند. اصلاح مصوب این نوبت کاهش قفل‌گیری/اعلان تکراری است: ثبت عملیات internalActive زیر همان قفل انتخاب، capture کار frame-local و containment بیرون همهٔ قفل‌ها، بازنشستگی عملیات پس از آزادسازی storage زیر قفل حسابداری، و حمل قفل‌های پس‌نوشتن فقط تا انتخاب بعدی، هرگز روی IO یا انتظار. reader/Bind همچنان guard/defer قبلی internalIO را دارند؛ helper مشترک فقط کار امنِ ثبت‌شده را اجرا می‌کند. سهمیهٔ منبع داخلی تا پایان استفادهٔ writer زنده می‌ماند. یک قاب جاری، FIFO،اولویت control/BusyBurst،deadline مطلق از انتخاب قاب،خطای terminal،SendState،مالکیت بافر،API/wire/default/سقف‌ها وD-041 ثابت‌اند. هدف کاهش سربار است، نه تضمین رفع همهٔ ردها یا گذشتن Gate.

مبنا HEAD=`b0562cf242ba97250d2d3bb00f26ae875574cda0` همراه تمام تغییرات قبلی، union269با اثر `8b4b98dcdaecbf2aa8019a14883ab4947bcc2978a105cb3afa227f0bb72da9aa` وCLI=`afac351063cee7eba8767714b5deacf5bd0896703cc3d2695ee48d7e50b1c255` است. تست‌های writer/priority/cancellation/credit/deadline/internal fault،race/shuffle وmake ci،سپسprobeهای متوالی before/after با حفظ تمام شکست‌ها اجرا و ثبت می‌شوند. تغییر تولیدی دیگری،بازتفسیر خطاهای تاریخی فاقد نوع،ماتریس/دوام کامل،OS tuning،کامیت/پوش/PR/merge/تگ/انتشار مجاز نیست. GF-602/603کاملOPEN،10Gb/s BACKLOG،GF-604 HOLD وGate DISABLED می‌مانند.

**ثبت نتیجه:** [گزارش اصلاح writer](archive/rev-2026-12/NETA_GO_R5_WRITER_FIX_2026-12-29.md)؛ زیرکار محدود DONE_LOCAL_WRITER_FIX_EVIDENCE،نه رفع کاملR5. دوsource اصلاح و267ورودی دیگر برابر،یکtestfile تازه و270ورودی نهایی بااثر `91f38e0fc3f6d3fc7f374abf3b5b8c54846b17ccf770cd4565b4152ad53b7576` ثبت شد. guard/defer دیگرcallerهایinternalIO ثابت؛capture/containment بیرونقفل وretirement پس ازstorage،انتخاب همچنان تک‌قابی وdeadline/SendState/اولویت/D-041 حفظ شد. دوregression باrace×20،gofirst173اصلی/893برگ،سه‌بستهrace/shuffle×20 با3980اصلی/18960برگ و1Example بدونfail/skip،make ci،66Python،ابزارrace وcluster-race موفق. شکست نخستِ آزمون تازه درUnbind بدونپاسخ حفظ وteardown همتا اصلاح شد. هشتmain+smoke،18فرایندexit0،20799158رخداد بدونافت/خطای recorder و170فایل باledger=`5a2f5f6b5a8e4c075b07cc73cdfeb857a7067601929eadbb9c7ce4a8a771c51a`. دوCLI متوازن قبل991690موفق/7949رد/361Timeout وپس998768موفق/1019رد/38Busy/175Timeout ازیک‌میلیونعرضه؛after-cpu17Timeout دارد دربرابرقبلصفر،وCPU/latency همهٔنمونه‌ها بهترنیست. هر8مولدNOT_QUALIFIED؛ششrootREJECT_HEALTH ودو50k فقطINCONCLUSIVE. تمام553Timeout باHandler/ReplyError همان هویت ولیبدونtype/snapshot جدیدند. نه batching/افزایشسقف/retry/API/wire/default یااختیاراصلاحبعدی،نهcommit/push/انتشار وOS tuning انجامشد. parentReply وGF-602/603کاملOPEN،10Gb/s BACKLOG،GF-604 HOLD وGate DISABLED می‌مانند.

## 123. ثبت و push بستهٔ کامل IO/writer و اطلاعات ادامه (2026-12-29)

**دستور صاحب پروژه:** «همه رو همراه اطلاعات ادامه کامیت و پوش کن».

ثبت همهٔ20فایل تغییرکردهٔ فعلی شاملاصلاحاتreader/handoff/writer،آزمون‌ها،ششگزارش §117–122 وچهارسند زنده،همراه checkpoint ادامه روی `docs/go-first-design-20261223` وpush عادی بههمانشاخه درorigin مجاز است. main وtagها تغییر نمی‌کنند؛force push،PR،merge وrelease مجاز نشده‌اند. artifacts خام،helperها وbinaryهای ignored محلی می‌مانند وforce-add نمی‌شوند؛این مرزانتقال درHANDOFF ثبت می‌شود.

مبنای قبل `b0562cf242ba97250d2d3bb00f26ae875574cda0` وremoteهمانrevision تأییدشد. تمام270ورودی نهایی بااثر `91f38e0fc3f6d3fc7f374abf3b5b8c54846b17ccf770cd4565b4152ad53b7576` باگیت‌هایموفق §122 دوباره برابرند؛دراینcheckpoint کدتولیدی تازه تغییر نمی‌کند. نتایجگیت بهworkinginputs مشخص متصل‌اند،نه ادعای CI رویPR SHA جدید. ادامهٔثبت‌شده شاملکارانجام‌شده،فرمان‌ها وhashهایشواهد،محدودیتبازپخش وparentهای بازاست؛revision دقیق ازcommit حامل checkpoint و تأییدpush ازrefدور تعیین می‌شود.

اینمجوز فقطهمینsave/push است و اختیاربازبرایcommit/push/اصلاحبعدی نیست. parentReply وGF-602/603کاملOPEN،10Gb/s BACKLOG،GF-604 HOLD وPerformance Gate DISABLED می‌مانند؛موارد NOT_QUALIFIED بهPASS یاrelease تبدیل نمی‌شوند.

## 124. تهیهٔ پیشنهاد محدود خروج فاز۶، بدون شروع اجرا (2026-12-29)

**دستور صاحب پروژه:** «برنامه خروج فاز۶». در حین بررسی، دربارهٔ شرط P99 تزریق≤۱۰۰µs پرسیدند: «این شرط از کجا میاد؟».

این دستور فقط تدوین [برنامهٔ خروج](archive/rev-2026-12/NETA_GO_PHASE6_EXIT_PLAN_2026-12-29.md) را مجاز می‌کند؛ وضعیت سند DRAFT / EXECUTION_NOT_STARTED است. سقف تلاش و گیت‌های تازه پیشنهاد مدیریت کارند، نه معیار جدید محصول یا تصمیم تصویب‌شدهٔ صاحب پروژه. کد، بار، معیارهای D-027/D-078، دامنهٔ §112 و وضعیت پذیرش تغییر نمی‌کنند. مجوزهای قبلی نه توسعه داده می‌شوند نه با این یادداشت لغو؛ در این نوبت هیچ اجرا/اصلاح تولیدی/کامیت/پوش/PR/merge/tag/release یا OS tuning انجام نمی‌شود.

منشأ عدد۱۰۰µs بند۴ بخش۳ R5-EVALUATION است؛ D-078 تصویب یکپارچهٔ روش، شامل اعتبار مولد، را ثبت می‌کند. استناد به همین ثبت است، نه نقل یک درخواست مستقل برای آن عدد. این شرط انتخاب روش سنجش است، نه الزام TCP/Go یا نتیجهٔ ریاضی نرخ۱۰۰k؛ متن بند، توجیه کمی عدد دقیق را ارائه نمی‌کند. پرسش فوق مجوز حذف یاافزایش حد نیست؛ تا تصمیم صریح تازه، روش موجود برای داوری رسمی باقی است. پیشنهاد برنامه، روشن‌کردن مبنا قبل از صرف تلاش بیشتر برای عبور عددی است.

پذیرش کامل از توقف مستند NO_GO/BLOCKED تفکیک می‌شود؛ دومی پایان دور کار است، نه بستن معیار اجرا‌نشده. تهیهٔ پیش‌نویس به‌عنوان زیرکار مستند می‌شود؛ parentReply وGF-602/603 OPEN،۱۰Gb/s BACKLOG،GF-604 HOLD وPerformance Gate DISABLED باقی‌اند. مبنا `f7785ea867d3ff0d92120ba0b9c27a97c0dbed8a` با درخت تمیز بود؛ این نوبت فقط سند برنامه وچهارسند زنده تغییر می‌کنند.

## 125. تفکیک داوری محلی از انطباق R5 و سلامت بار (2026-12-29)

**دستور صاحب پروژه:** «تفکیک داوری محلی» پس از بازبینی معیار مولد. تغییر فقط ابزار داوری محلی، تست‌ها و اسناد مرتبط است: صحت ثبت/حسابداری، انطباق با شروط زمان‌بندی مصوب و سلامت بار مشاهده‌شده سه رأی مستقل بگیرند. نامعتبرشدن زمان‌بندی، خودبه‌خود خرابی مستقل مولد نامیده نمی‌شود؛ شکست قطعی سلامت نیز به‌دلیل نقص ابزار حذف نمی‌شود.

حد۱۰۰µs،نرخ±۱٪،لغزش انتهایی۱ms و داوری رسمی D-078 ثابت می‌مانند. فیلد قدیمی local_generator_gate و معنای سخت‌گیرانهٔ آن برای سازگاری حفظ و خروجی جدید به‌صورت افزایشی با دامنه و دلایل صریح ارائه می‌شود. هیچ رأی محلی مجوز قبول R5،SLA،بستن۶۰۲/۶۰۳ یا انتشار نیست. مبنا `f7785ea867d3ff0d92120ba0b9c27a97c0dbed8a` با پنج سندِ کامیت‌نشدهٔ §124 محفوظ است. baseline ابزار۶۶تست موفق بود؛ نتیجهٔ پس از تغییر جدا ثبت خواهد شد. اجرای بار تازه،اصلاح runtime/API/wire/default/سقف‌ها،OS tuning،کامیت/پوش/PR/merge/tag/release مجاز نیست.

**نتیجهٔ اجرا:** دو فایل Python داوری/تست وراهنمای R5-TOOLS به‌روزرسانی شدند. `local_assessment` درهرrun وکنسول capture،pacing وhealth را مستقل نشان می‌دهد؛ source-accounting درdry دامنهٔ محدود دارد وTCP علاوه برآن raw_verified وevent_reconciliation_complete می‌خواهد. نقص شمارنده/نتیجه، قبولی یاloss قطعی نمی‌سازد؛ شکست سلامت معلوم حتی بانقص capture/pacing محفوظ است. فیلد قدیمی،رأی رسمی/ماتریس،قالبraw،runtime و معیارهای پذیرش تغییر نکردند. نتیجه‌های قبلی دست‌نخورده‌اند وqualification همیشه NOT_ESTABLISHED/Gate DISABLED است.

گیت نهایی با همان ورودی‌های نهایی دوبار اجرا شد؛ focused۲۲ وکل۸۳تست،بدونfail/skip،هر دوexit0/OK. آزمون main فقط باsubprocess کاملاًmock است؛ هیچ باینریGo یابارشبکه اجرا نشد. فرمان‌های واقعی:

```bash
python3 -I -B -m unittest discover -s scripts/qualification -p 'test_r5_single_host.py' -v
```

```bash
python3 -I -B -m unittest discover -s scripts/qualification -p 'test_r5_*.py' -v
```

شواهد در `artifacts/r5-local-assessment-tests-20261229T100603374470Z/verification.json` بافرمان،exit،hash ورودی وlog واقعی محفوظ‌اند. helper SHA256=`bc6ab847439283561344bae7c99a0e5df1653dfa33867fa17529e19bdc72f9b6`؛test SHA256=`5d680a1ac7c04e956a46b009be50bc31dd74c10661acfd38bba9053c99c911da`؛ ورودی‌ها پیش/پس تست ثابت بودند. baseline۶۶ ویک دور میانی۲۱/۸۲نیز موفق بودند؛ دور نهایی شاملtest افزودهٔJSON/console است. make ci/Go gates تکرار نشدند چون کدGo ثابت است وPR/merge نداریم. GF-602/603 وparentReply OPEN،۱۰Gb/s BACKLOG،GF-604 HOLD وGate DISABLED باقی‌اند؛ کامیت/پوش/انتشار انجام نشد.

## 126. ثبت و push برنامهٔ خروج، داوری محلی و اطلاعات ادامه (2026-12-29)

**دستور صاحب پروژه:** «همه رو همراه اطلاعات ادامه کامیت و پوش کن».

تمام هشت فایل جاری،شاملدوPython ابزار/تست،راهنمای R5-TOOLS،پیش‌نویس برنامهٔ خروج وچهارسند زنده،همراه checkpoint ادامه روی `docs/go-first-design-20261223` وpush عادی بههمانشاخه درorigin مجاز است. main/tagها،force push،PR/merge/release تغییر/مجوزی ندارند. artifacts ignored واردGit وforce-add نمی‌شوند؛مرزانتقال وشرایط بازتولید درHANDOFF ثبت می‌شود. مجوز فقطهمینبسته است،نه اختیاربازبرایعملیات بعدی.

مبنای محلی وref زندهٔ origin شاخه پیش ازثبت،هردو `f7785ea867d3ff0d92120ba0b9c27a97c0dbed8a` تأییدشدند؛main ریموت همان `4ac9974e6a55fb84804657ee181d6f4ab324aa2f` بود. ورودی‌هایدوگانه وhash لاگ‌هایfocused۲۲/کل۸۳ باverification §125 برابرند؛ legacy-compatibility.json همسانی همهٔفیلدهایقدیمی در۱۴fixture مصنوعی را ثبت دارد. ۸۳تست ابزار دراینcheckpoint دوبارهexit0/OK شد. بررسی whitespace وsecret-patternهایهشتفایل موفق بود؛هیچکدتولیدیGo،protocol،حد۱۰۰µs یاداوری رسمی تغییرنکرده وگیتGo/بارتازه اجرا نشد.

این ثبت پیش ازعملیات نوشته می‌شود؛revision دقیق،commit حامل checkpoint است ونتیجهٔpush باید باrefدور تطبیق داده شود. ثبت Git برنامه راازDRAFT بهتصویب‌شده تبدیل نمی‌کند. GF-602/603 وparentReply OPEN،۱۰Gb/s BACKLOG،GF-604 HOLD وPerformance Gate DISABLED می‌مانند؛صلاحیت/SLA/انتشار اعلام نمی‌شود.

## 127. اصلاح چهار نقص رفتاری ممیزی Go-first (2026-12-29)

**دستور صاحب پروژه:** «اصلاح هر چهار مورد».

بر مبنای `fe0f7730777b33e6686a3fced6d715bc0a98dd3e` و [ممیزی ۷۹ تصمیم](archive/rev-2026-12/NETA_GO_GF_IMPL_AUDIT_2026-12-29.md)، اصلاح کد داخلی Go-first و آزمون‌های رگرسیون برای GF-FIX-016 (لغو و مهلت پیش از واگذاری به Writer)، GF-FIX-029 (پایان فرصت پاسخ در Stop)، GF-FIX-022 (منع بازیابی پس از Unbind عمدی) و GF-FIX-034 (بازگشت اعتبار بایتی بدون پاسخ) مجاز شد. مبنا همان قراردادهای D-016/051، D-029/075/076، D-022 و D-033/034 است. تغییر API، wire، پیش‌فرض‌ها یا معیارها، کمپین R5، commit/push و انتشار در دامنه نیستند. نتیجهٔ آزمون و وضعیت هر مورد جداگانه در TASKS و HANDOFF ثبت می‌شود.

## 128. تکمیل شواهد D-020 و D-036 (2026-12-29)

**دستور صاحب پروژه:** «تکمیل شواهد» در پاسخ به پیشنهاد تکمیل پوشش دو مورد باقی‌ماندهٔ [ممیزی](archive/rev-2026-12/NETA_GO_GF_IMPL_AUDIT_2026-12-29.md#L35).

دامنه، تست و نمونهٔ اجرایی و ثبت شواهد روی ورودی‌های §127 است: مرزهای ظرفیت پیش‌فرض و سفارشی در دو سطح و دو جهت، نگهداری اعتبار هنگام اجرای تابع و کنارگذاشتن پاسخ دیرهنگام A در برنامه پس از B هم‌شماره. سنجش حسابداری داخلی از تبادل واقعی روی شبکه جدا گزارش شود. این دستور شامل تغییر کد تولیدی، پیش‌فرض یا قرارداد، آزمون بار R5، commit/push یا انتشار نیست.
