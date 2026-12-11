# بازبینی معماری، Performance و سادگی استفاده — neta-go (2026-12-10)

**نقش بازبین:** معمار / برنامه‌نویس ارشد (Claude Code)
**Source بازبینی‌شده:** `main` در `d81608f` (کد runtime یکسان با `v1.0.0`)
**هدف مالک:** سادگی استفاده + Performance بالا
**وضعیت:** گزارش و پیشنهاد. **هیچ تغییری در کد داده نشده است.** همه‌ی تسک‌ها در `TASKS.md` با وضعیت `PROPOSED` ثبت شده‌اند. اجرای هر تسکی که روی Production code، Public API یا قراردادهای تأییدشده (مثلاً QA-004 Linear Scan یا Q-003-R1 callback isolation) اثر بگذارد، به مجوز صریح مالک نیاز دارد.

---

## 1. خلاصه‌ی مدیریتی

| جنبه | ارزیابی | توضیح کوتاه |
|---|---|---|
| درستی و پایداری | **قوی** | قراردادها دقیق‌اند: admission با Completion همیشه دقیقاً یک بار settle می‌شود، budgetها محدودند و rollback در همه‌ی مسیرها انجام می‌شود. race، fuzz، golden C++ و interop زنده هم هست. |
| امنیت حافظه / DoS پایه | **خوب** | Body پیش از allocate بررسی می‌شود، Bind body محدود است، Pre-Bind حد دارد و همه‌ی صف‌ها bounded هستند. |
| Performance | **متوسط؛ گلوگاه دارد** | به ازای هر Frame یک یا چند syscall اجرا می‌شود و batching وجود ندارد. Control loop با هر پیام بیدار می‌شود و pendingها را O(n) اسکن می‌کند. حدود ۸ goroutine hand-off در هر round-trip رخ می‌دهد و ۱۵ تا ۲۱ alloc/op دارد. **با افزایش CPU کندتر می‌شود.** |
| سادگی استفاده | **متوسط رو به پایین** | API فقط callback است و helper همگام ندارد. ۶۰ Option عمومی وجود دارد. Client متد Send ندارد. Server امکان lookup بر اساس SystemID ندارد. Dialer/Listener قابل تعویض نیست (پس TLS ندارد). |
| نگه‌داری‌پذیری | **متوسط** | `Session` حدود ۶۰ فیلد و ۱۵ flag بولی دارد. حدود 1.8MB سند فرایندی در برابر حدود 6.5k خط کد production وجود دارد. |

**مهم‌ترین نتیجه:** هسته‌ی کتابخانه از نظر درستی خیلی محکم است، ولی برای «Performance بالا» سه گلوگاه ساختاری دارد: **I/O بدون batch**، **Control loop با اسکن خطی و بیدار شدن به ازای هر پیام**، و **hand-off و lock زیاد در هر پیام**. هر سه بدون تغییر Wire یا Public API قابل رفع‌اند. برای «سادگی»، چند افزونه‌ی **additive** (سازگار با v1، یعنی v1.1.0) بیشترین اثر را دارند: `Request(ctx)` همگام، متدهای Send روی Client، `Server.Session(id)` و Dialer/Listener سفارشی.

---

## 2. شواهد Performance

### 2.1 اندازه‌گیری محلی (advisory، نه Qualification)
محیط: WSL2، 4 vCPU، Go 1.27.1، loopback، `-benchtime=1s`. پر از نویز است و **SLA یا Baseline نیست**. فقط جهت روند را نشان می‌دهد.

| Benchmark | `-cpu 1` | `-cpu 4` | allocs/op |
|---|---:|---:|---:|
| RequestResponse 64B، 1 Session، 1 producer | 25,163 ops/s | **9,713 ops/s** | 21 |
| RequestResponse 64B، 1 Session، 16 producers | 39,281 | **17,107** | 16–18 |
| RequestResponse 1KiB، 1 Session، 64 producers | 37,177 | **22,423** | 15–17 |
| SendNoWait 1KiB، 1 Session، 1 producer | 32,867 | **14,243** | 14 |
| SendNoWait 4KiB، 8 Sessions، 32 producers | 39,265 | 65,914 | 12–13 |
| PendingDeadlineScan، 128 / 512 / 8192 pending | 2.3µs / 9.9µs / 186µs در هر wake | | 0 |

### 2.2 شواهد CI از Phase 8 (`.codex/archive/design-2026-11/NETA_GO_PHASE_8_PERFORMANCE_BASELINE_2026-11-17.md`)
- Profile 256B: 1 CPU → **82,947 ops/s**، 4 CPU → **61,187 ops/s**. یعنی همان الگوی «کندتر با CPU بیشتر».
- CPU profile: **`Syscall6` حدود 35% flat**، `selectgo` حدود 10%. Payload بزرگ: `memclrNoHeapPointers` حدود **20%**.
- Payload نزدیک 1 MiB: **حدود 4.19 MB/op**. یعنی ۴ کپی کامل در هر round-trip.

**تفسیر:** وقتی افزایش هسته throughput یک Session را کم می‌کند، گلوگاه CPU نیست. گلوگاه **هماهنگی بین goroutineها** است (wakeup میان هسته‌ها، lock handoff) به‌علاوه‌ی **syscall به ازای هر Frame**.

---

## 3. یافته‌های Performance (به ترتیب اثر)

### PERF-F1 — Writer: یک syscall و دو `SetWriteDeadline` برای هر Frame (اثر: خیلی زیاد)
`writerLoop` در هر دور **فقط یک Frame** برمی‌دارد و `writeFullFrameUntil` را صدا می‌زند (`session_transport.go:519-615`، `617-643`). این تابع هر بار `SetWriteDeadline(deadline)` و بعد `SetWriteDeadline(time.Time{})` را اجرا می‌کند و سپس `conn.Write` را. زیر بار، ده‌ها Frame در صف منتظرند ولی هر کدام جداگانه نوشته می‌شوند.
**پیشنهاد:** هر بار همه‌ی Frameهای آماده را بردار (تا سقف N Frame یا M بایت، با حفظ ترتیب control → app → barrier). آن‌ها را با `net.Buffers` و `writev` در **یک syscall** بنویس و deadline را **یک بار برای کل batch** تنظیم کن. Write timeout را می‌توان per-batch و متناسب با اندازه تعریف کرد. پیش از اجرا باید با قرارداد API-002 درباره‌ی Write timeout تطبیق داده شود.

### PERF-F2 — Reader بدون buffer: حداقل ۳ syscall و دو `SetReadDeadline` برای هر Frame (اثر: زیاد)
`readFrame` ابتدا ۱ بایت، بعد ۹ بایت و بعد Body را با `io.ReadFull` مستقیم از `net.Conn` می‌خواند (`session_transport.go:36-159`). در حالت Bound هم دو بار `SetReadDeadline` می‌زند. خواندن یک‌بایتی برای لنگر کردن Frame Assembly Timeout به «اولین بایت» است.
**پیشنهاد:** برای هر Session یک `bufio.Reader` بگذار (مثلاً 32 تا 64 KiB، که در ledger هم حساب شود). اگر کل Frame در buffer موجود است، deadline لازم نیست. Deadline فقط وقتی تنظیم شود که Frame **ناقص** دریافت شده، با لنگر روی زمان دریافت اولین بایت. این همان معنای قرارداد را حفظ می‌کند و syscallها را برای Frameهای کوچک به حدود 1/N می‌رساند.

### PERF-F3 — Control loop با هر Send، هر Frame ورودی و هر Write بیدار می‌شود و pendingها را دو بار خطی اسکن می‌کند (اثر: زیاد)
`signalControl()` در `SendRequest`، `SendNoWait`، `SendResponse`، `handleInboundFrame`، `writerLoop` و `releasePending` صدا زده می‌شود. هر wake در `controlLoop` (`session_control.go`) زیر **`dispatchMu` و `mu` با هم** این‌ها را اجرا می‌کند:
1. حلقه روی کل `s.pending` برای timeout
2. `nextDeadlineLocked()` که دوباره روی کل `s.pending` می‌چرخد
3. `timer.Stop/Reset`

نتیجه این است که هزینه‌ی هر پیام O(pending) است و در همین مدت قفل Session گرفته شده و Senderها را block می‌کند. با 128 pending پیش‌فرض، حدود 2.3µs زیر قفل برای **هر** پیام صرف می‌شود. با 512 pending حدود 10µs. این به‌تنهایی سقف حدود 100k msg/s در Session را توضیح می‌دهد.
**نکته‌ی کلیدی:** `requestTimeout` برای هر Session ثابت است، پس deadlineها **به ترتیب admission یکنواخت‌اند**. یک صف FIFO (ring یا linked list به ترتیب admission) کافی است: فقط سر صف بررسی می‌شود و هزینه O(1) است. Control loop هم دیگر لازم نیست با هر Send بیدار شود، چون deadline جدید هیچ‌وقت زودتر از سر صف نیست. فقط وقتی صف خالی بود timer را arm کن.
**مانع فرایندی:** در QA-004 تصمیم «Linear Scan preserved» ثبت شده است. این تغییر **تصمیم جدید مالک** لازم دارد، ولی ابزار سنجش (`BenchmarkPendingDeadlineDetection`) از قبل آماده است.

### PERF-F4 — Hand-off زیاد بین goroutineها در هر round-trip (اثر: زیاد در چندهسته‌ای)
مسیر یک Request/Response به این ترتیب است: producer → (cond) Writer → شبکه → Reader سرور → (pool) Application worker → (cond) Writer سرور → Reader کلاینت → (pool) Completion worker. Control loop هر دو طرف هم چند بار بیدار می‌شود. یعنی حدود ۸ wakeup که هر کدام می‌تواند به هسته‌ی دیگری برود. داده‌ها هم همین را نشان می‌دهند: 1 CPU سریع‌تر از 4 CPU است.
**پیشنهاد:** (الف) F1 تا F3 تعداد wakeup را کم می‌کنند. (ب) اندازه‌گیری با `go tool trace` و `-cpu 1,2,4,8`. (ج) اگر کافی نبود، یک **Option اختیاری** برای اجرای Completion روی Reader (برای callbackهای کوتاه و non-blocking)، یا spin کوتاه پیش از park. بند (ج) با Q-003-R1 (callback هرگز inline روی Reader نیست) تعارض دارد و **فقط با تصمیم مالک** شدنی است.

### PERF-F5 — Lock زیاد و قفل مشترک owner-wide (اثر: متوسط تا زیاد روی Server)
- `SendRequest` دو بار `s.mu` را می‌گیرد، ledger owner را می‌گیرد (`reserveApplicationFrame` و `reserveRequest`، دو lock جدا)، و یک wake هم دارد.
- آزادسازی در `releaseOutgoingApplicationReservationLocked` دو lock جدا روی ledger می‌گیرد (`releaseQueuedApplication` و `releaseRetainedApplication`).
- Worker pool برای هر class **یک mutex برای کل Server** دارد (`callbackWorkerPool.mu`). هر callback حدود ۴ بار آن را می‌گیرد: enqueue، nextCandidate، dispatchCandidate و finishCallback. `dispatchCandidate` در کنارش `session.dispatchMu` و `session.mu` را هم می‌گیرد. با هزاران Session روی Server، این قفل نقطه‌ی رقابت مشترک است.
- Getterهای پرتکرار (`State`، `ProtocolVersion`، `SystemID`) mutex می‌گیرند. `CurrentSession` سه بار lock می‌کند.

**پیشنهاد:** ادغام عملیات ledger در یک تراکنش، یا atomic counter با CAS برای budgetها. Shard کردن worker pool (مثلاً بر اساس hash Session به GOMAXPROCS قسمت). Atomic برای getterها. Mutex profile در 4/8/16 CPU پیش و پس از تغییر.

### PERF-F6 — Allocation زیاد: 15 تا 21 alloc برای هر round-trip (اثر: متوسط)
منابع (از profile فاز 8 و خواندن کد):
- `buildStreamFrame`: `make` (همراه با memclr) و بعد `copy`
- `pendingRequest`
- `outboundFrame`
- دو closure (`run` و `cancel`) در هر `callbackTask` (completion، OnRequest)
- `inboundFrame` و charge structها
- رشد slice در صف‌ها با الگوی `q = q[1:]` که بعد از هر چرخه `append` را مجبور به تخصیص دوباره می‌کند

**پیشنهاد (بدون نقض PERF-002):**
- `pendingRequest` را درون یک struct مشترک با `outboundFrame` بگذار.
- به جای closure، task با «نوع» و فیلدهای داده (`kind`, `seq`, `payload`, `charge`) داشته باش.
- ring buffer با ظرفیت `maxOutgoingApplicationFrames` برای صف‌ها.
- در `buildStreamFrame` از `append(header[:0:0], ...)` یا `bytes.Clone` استفاده کن تا memclr روی Payload حذف شود؛ این برای Payload بزرگ حدود 20% CPU است.

هدف: **≤ 8 alloc/op** برای RR.

### PERF-F7 — چهار کپی برای Payload بزرگ (اثر: متوسط برای Payload بزرگ)
قرارداد snapshot (کپی خروجی) و owned payload (Body ورودی تازه) عمداً ۴ کپی در round-trip ایجاد می‌کند. برای Payloadهای چند صد KB این هزینه غالب است.
**پیشنهاد:** API **اختیاری و additive** برای انتقال مالکیت، مثلاً `SendRequestOwned(buf)` که buffer را بدون کپی صاحب می‌شود و header را با `writev` جدا می‌نویسد. تصمیم API است و تأیید مالک لازم دارد.

---

## 4. یافته‌های سادگی استفاده

### USE-F1 — API فقط callback است و helper همگام ندارد (اثر: خیلی زیاد)
هر کاربر برای یک Request ساده باید channel، closure و select بسازد (`examples/client/main.go:79-100`). رایج‌ترین مورد استفاده سخت‌ترین شکل را دارد.
**پیشنهاد (additive):** `func (s *Session) Request(ctx context.Context, payload []byte) (Response, error)`. این متد روی همان `SendRequest` ساخته می‌شود. لغو `ctx` فقط انتظار را تمام می‌کند و Completion همچنان دقیقاً یک بار settle می‌شود، پس قرارداد حفظ می‌شود.

### USE-F2 — Client متد Send ندارد (اثر: زیاد)
کاربر باید هر بار `CurrentSession()` را صدا بزند و بین آن و `SendRequest` با reconnect مسابقه دارد.
**پیشنهاد:** `Client.SendRequest`، `Client.SendNoWait` و `Client.Request(ctx, …)` که Session جاری را resolve می‌کنند و در حالت قطع `ErrNotBound` برمی‌گردانند.

### USE-F3 — Server امکان lookup یا enumerate Session ندارد (اثر: زیاد برای Routerها)
Server خودش `boundIDs map[string]*Session` را نگه می‌دارد، ولی کاربر (مثل `examples/server-peer-router/registry.go`) مجبور است registry موازی با OnBound/OnClose و mutex بسازد.
**پیشنهاد:** `Server.Session(systemID string) (*Session, bool)` و `Server.Sessions() []*Session` (snapshot).

### USE-F4 — ۶۰ Option عمومی و دوتایی Client/Server (اثر: متوسط)
۱۲ Option worker و budget هم با پیشوند `WithClient…` و هم با `WithServer…` تکرار شده‌اند. کاربر تازه‌کار نمی‌داند کدام مهم است.
**پیشنهاد:**
- در مستندات، Optionها را سه‌سطحی کن: Basic شامل حدود ۶ Option (Address، SystemID، Handlerها، RequestTimeout، ProtocolVersion)، Tuning و Advanced.
- Option گروهی additive، مثلاً `WithClientWorkers(app, completion, onClose)`.
- هیچ Optionی در v1 حذف نشود.

### USE-F5 — Transport قابل تعویض نیست، پس TLS و Unix socket ندارد (اثر: زیاد برای Production)
`net.Dialer{}` و `net.Listen("tcp")` hard-code شده‌اند. چون Bind احراز هویت نیست، نبود TLS برای استفاده‌ی Production روی شبکه‌ی غیرقابل‌اعتماد مانع جدی است. نبود hook برای `net.Pipe` تست کاربر را هم سخت می‌کند.
**پیشنهاد:** `WithClientDialer(func(ctx, network, addr string) (net.Conn, error))` و `WithServerListener(net.Listener)`.

### USE-F6 — Observability ندارد (اثر: متوسط)
فقط `Session.Diagnostics()` برای panicها وجود دارد. اطلاعاتی مثل عمق صف، pending، تعداد worker، bytes و frames در دسترس کاربر نیست، با اینکه snapshot داخلی (`callbackWorkerPoolSnapshot`) از قبل هست.
**پیشنهاد:** `Session.Stats()` و `Client.Stats()`/`Server.Stats()` از نوع struct با فیلدهای ساده، به‌علاوه‌ی Option اختیاری `*slog.Logger` برای رویدادهای lifecycle.

### USE-F7 — جزئیات کوچک
- `Response.Status` از نوع `uint8` خام است و ثابت عمومی `StatusOK`/`StatusFailed` ندارد.
- خطای `SendRequest(nil handler)` sentinel نیست.
- README هنوز بخش «Pin the integration release candidate» را دارد که بعد از GA گیج‌کننده است.
- Quick start در README باید زیر ۲۰ خط باشد.

---

## 5. امنیت و Robustness

| مورد | وضعیت | پیشنهاد |
|---|---|---|
| Body قبل از allocate بررسی می‌شود؛ Bind body حداکثر 21 بایت | خوب | — |
| Pre-Bind: 128 slot × 30s timeout | قابل سوءاستفاده | یک مهاجم با 128 اتصال بی‌صدا، هر 30 ثانیه پذیرش اتصال جدید را قفل می‌کند. پیشنهاد: timeout پیش‌فرض کوتاه‌تر (5 تا 10 ثانیه) یا محدودیت per-IP. تغییر پیش‌فرض تأیید مالک لازم دارد. |
| TLS / احراز هویت | ندارد | از طریق USE-F5. در مستندات صریح‌تر ذکر شود. |
| `net.Error.Temporary()` در accept loop | منسوخ (Go 1.18) | backoff نمایی شبیه `net/http` با سقف 1 ثانیه. |
| OnClose blocked، credit را تا ابد نگه می‌دارد | مستند است | در Stats قابل مشاهده شود. |

---

## 6. کیفیت کد و نگه‌داری‌پذیری

- **نقاط قوت:** stdlib-only؛ لایه‌ی `internal/wire` تمیز و fuzz-شده؛ invariantها در comment توضیح داده شده‌اند؛ rollback کامل در مسیرهای admission؛ تست race، interop و fault-injection.
- **پیچیدگی State:** `Session` حدود ۶۰ فیلد دارد، از جمله حدود ۱۵ flag بولی (`bindRequestWriting/Sent`، `enquireLink*` و غیره) و دو mutex (`mu` و `dispatchMu`) با ترتیب قفل غیربدیهی. پیشنهاد: پس از کارهای Performance، state machine صریح‌تر (sub-struct برای bind، unbind و probe).
- **کد مرده یا ریز:**
  - `if` خالی در `newSessionWithResources`
  - `connectAttempt` مقدار `(error, bool)` برمی‌گرداند (غیر idiomatic)
  - `err.(net.Error)` به جای `errors.As` در `writeFullFrameUntil`
- **CI:** `staticcheck` و `govulncheck` اجرا نمی‌شوند.
- **تست‌ها:** نام فایل‌ها بر اساس شناسه‌ی فرایند است (`qa007_*`، `phase_q_cor02_*`). `session_test.go` حدود 70KB است. پیشنهاد: نام‌گذاری بر اساس رفتار.
- **بار فرایندی:** `.codex` حدود 1.8MB است (HANDOFF و DECISION_LOG هر کدام حدود 200KB) و بنرهای وضعیت در README، TASKS و HANDOFF تکرار شده‌اند. این برای پروژه‌ای با حدود 6.5k خط کد هزینه‌ی نگه‌داری بالایی دارد. پیشنهاد: یک `STATUS.md` کوتاه و آرشیو تاریخچه. تصمیم با مالک است.

---

## 7. ترتیب پیشنهادی اجرا

1. **موج ۱، Performance بدون تغییر API** (بیشترین اثر): REV-P01 (writev batching)، REV-P02 (buffered reader)، REV-P03 (deadline FIFO با O(1) و بدون wake برای هر پیام). برای هر کدام اندازه‌گیری قبل و بعد با `benchstat` انجام شود، advisory و بدون ادعای SLA.
2. **موج ۲، سادگی (additive، v1.1.0):** REV-U01 (`Request(ctx)`)، REV-U02 (Send روی Client)، REV-U03 (`Server.Session`)، REV-U06 (Dialer/Listener)
3. **موج ۳:** REV-P04/P05/P06 (alloc، lock، scaling چندهسته‌ای)، REV-U07 (Stats)، REV-Q01 (lint در CI)
4. **موج ۴:** بقیه‌ی موارد P2/P3

هر موج روی branch جدا و از طریق PR انجام می‌شود. required checkها، race و interop C++ باید سبز بمانند. **Wire format تغییر نمی‌کند.**

تسک‌ها: `.codex/TASKS.md`، بخش «Architecture / Performance / Usability review backlog — 2026-12-10».
