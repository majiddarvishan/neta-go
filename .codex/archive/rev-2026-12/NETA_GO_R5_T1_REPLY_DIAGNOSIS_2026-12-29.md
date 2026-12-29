# R5 — بررسی محدود خطای Reply در تک‌نشست

تاریخ محلی: ۲۰۲۶-۱۲-۲۹؛ مجوز: DECISION_LOG §117؛ مبنا: `b0562cf242ba97250d2d3bb00f26ae875574cda0` روی `docs/go-first-design-20261223`.

## نتیجه و وضعیت

**بررسی و ثبت شواهد انجام شد، اما علت خطاهای تاریخی همچنان INCONCLUSIVE است.** در هشت capture محدود TCP، خطای Reply یا timeout بازتولید نشد. نبود بازتولید، رفع مشکل یا رد فرضیهٔ اشباع صف نیست. وضعیت علت‌یابی `R5-T1-REPLY-DIAG` باز می‌ماند؛ زیرکار آماده‌سازی/اعتبارسنجی ابزار و اجرای این مطالعه انجام شده است.

در آزمون کنترل‌شدهٔ جدا، ابزارگذاری روی مسیر واقعی Reply دو رد `ErrCapacity` را با صف یک‌قابیِ عمداً پر دید؛ این اعتبارسنجی حسگر است، **نه** بازتولید خطای اجرای R5 یا دلیل انتساب۶۷خطای قدیمی به ظرفیت. هیچ fix تولیدی، retry، batching، تغییر API/wire/default/صف/timeout یا تنظیم OS اعمال نشد. کامیت/پوش/PR/انتشار انجام نشده است. Performance Gate خاموش، GF-602/603 کامل OPEN،۱۰Gb/s دومیزبانی BACKLOG و GF-604 HOLD هستند.

## مسئلهٔ تاریخی که پاک نشده است

[گزارش اصلاح TCP](NETA_GO_R5_TCP_FIX_2026-12-28.md) و `artifacts/r5-runtime-wake-fix-20261228-v2/t1-timeout-audit.json` مرجع اجرای قبلی‌اند:

- measurement در T/۱:۵۰۰۰۰۰عرضه =۳۹۱۴۳۴موفق +۱۰۸۴۳۲رد مستقیم +۶۴Busy +۷۰Timeout.
- از۷۰Timeout،۶۷شناسه Handler و سپس `KindReply/ResultError` دارند؛۳شناسه هیچ Handler ثبت‌شده ندارند.
- raw قدیمی نوع/متن خطای Reply یا snapshot ظرفیت همان لحظه را ندارد. دادهٔ جدید نمی‌تواند این فیلدهای ثبت‌نشده را بازسازی کند.
- شمارنده‌های مقصد `SessionQueueFull=67`، `BusySent=64` و `BusyDropped=3` مربوط به مسیر رد ورودی‌اند؛ برابری عددها، علت ReplyError یا هویت دقیق۳شناسهٔ بدون Handler را ثابت نمی‌کند.

هیچ‌یک از این شکست‌ها با موفقیت درخواست‌های پذیرفته‌شدهٔ اجراهای تازه جایگزین نشده‌اند.

## روش و مرز ابزارگذاری

همهٔ فایل‌های آزمایشی در `artifacts/r5-t1-reply-diagnose-20261229/` هستند؛ `go.mod` مرزی پیش از فایل‌های Go ایجاد شد تا overlay-onlyها بستهٔ محصول شمرده نشوند. فایل واقعی تولیدی تغییر نکرده است.

دو مشاهده به نسخهٔ موقت افزوده شد:

1. فقط در شاخهٔ خطای `respond`، پس از `outputCapacityLocked(len(payload), false, false, 0)` و پیش از بازگرداندن همان خطا، snapshot زیر قفل‌های موجود entry/owner گرفته شد. هیچ قاب یا credit اضافه/کم نمی‌شود.
2. adapter همان یک فراخوانی `req.Reply(payload, StatusOK)` را انجام می‌دهد؛ در صورت خطا، نوع/متن/کلاس و شناسهٔ payload، connection محلی و sequence ثبت و **همان خطا** بازگردانده می‌شود. هیچ retry وجود ندارد.

فایل‌های overlay: `message_output_diag.go`، `endpoint_candidate_diag.go`، `gofirst_diagnostic.go`، `r5_diagnostic.go` و `instrumentation_test.go`؛ mapping در `overlay.json` و diff دو فایل کپی‌شده در `instrumentation.patch` محفوظ است. helper آزمون اولیه در `gofirst_diagnostic_test.go` است. این overlay توابع کمکی داخلیِ مختص باینری آزمایشی دارد، نه API جدید کتابخانهٔ واقعی.

مشاهدات bounded هستند: حداکثر۴۰۹۶snapshot و۴۰۹۶خطای API در هر فرایند؛ مجموع شمارنده‌ها و۱۲کلاس خطا پس از پرشدن نمونه‌ها نیز ادامه می‌یابند. کلاس‌ها به‌ترتیب: capacity، closed، stopped، stopping، not_connected، connection_changed، invalid_token، invalid_argument، protocol، internal، timeout_or_cancel و other. snapshot تعداد صف‌های خروجی/ورودی، appRunning، فرصت پاسخ، شمارنده‌ها و سقف‌های session/owner و وضعیت draining/unbind/closed را دارد.

شش بیت mask دقیقاً شرط‌های خروجی هستند:۱=تعداد قاب session،۲=تعداد قاب owner،۴=بایت صف session،۸=بایت صف owner،۱۶=ApplicationBytes نشست و۳۲=ApplicationBytes مالک. در شرط بایت، اندازهٔ payload به‌اضافهٔ۱۰بایت header لحاظ می‌شود. این مسیر Reply، محدودیت Pending/Async/Response reservation را بررسی نمی‌کند؛ پارامترهای pending/async آن false هستند.

تشخیص هویت در helper صرفاً header/payload-length است؛ اعتبار کامل payload را مسیر معمول Generator/DecodePayload می‌سنجد. تطبیق باید با raw معتبر انجام شود، نه فقط `IdentityHeaderRecognized`. connection عمومی process-local است: snapshot و API در همان نقش با connection/sequence متصل می‌شوند؛ دو فرایند با ID/session/phase/direction تطبیق می‌یابند، نه فرض یکسان‌بودن ConnectionID دو طرف.

**ساعت:** raw معمول از CLOCK_MONOTONIC مشترک Linux، با boot ID و time namespace برابر و `--same-host-monotonic` استفاده می‌کند. `WallNS` در sidecar تشخیصی Unix wall clock است و فقط برای debug؛ از آن one-way یا تبدیل با raw مشتق نشده است. هیچ PTP/clock.csv یا RTT/2 ساختگی وجود ندارد. مسیر failure-only قفل/ثبت اضافه دارد؛ نبود خطا، سربار کل باینری آزمایشی را صفر نمی‌کند.

## اجراها و نتایج measurement

هر مورد: candidate، mode=T، یک نشست، payload۱۰۲۴، Async، warmup یک ثانیه، measurement پنج ثانیه، drain حداکثر۳۵ثانیه، timeout پیش‌فرض۳۰ثانیه، spin-window=100us و فقط loopback. موارد متوالی اجرا شدند؛ sorting/reconciliation پس از پایان بار بود. دو CLI کنترل با باینری بدون overlay هستند؛ سه مورد۱۰۰هزار/ثانیهٔ diagnostic با همان GOMAXPROCS=6، یک کنترل بار۵۰هزار و دو probe اضافی با سقف هم‌زمانی۲و۱ هستند. دو مورد آخر شرایط اصلی را بازنمایی نمی‌کنند.

| capture | GOMAXPROCS هر فرایند | نرخ/ثانیه | عرضه | موفق | رد مستقیم | Busy / Timeout / ReplyError | P99 تزریق، کران‌بالا µs |
|---|---:|---:|---:|---:|---:|---:|---:|
| control-before | 6 | 100000 | 500000 | 338580 | 161420 | 0 / 0 / 0 | 597.8 |
| diagnostic-1 | 6 | 100000 | 500000 | 335643 | 164357 | 0 / 0 / 0 | 613.9 |
| diagnostic-2 | 6 | 100000 | 500000 | 329904 | 170096 | 0 / 0 / 0 | 795.5 |
| diagnostic-cpu | 6 | 100000 | 500000 | 337383 | 162617 | 0 / 0 / 0 | 697.8 |
| diagnostic-50k | 6 | 50000 | 250000 | 216132 | 33868 | 0 / 0 / 0 | 168.0 |
| control-after | 6 | 100000 | 500000 | 318743 | 181257 | 0 / 0 / 0 | 1570.8 |
| parallelism-2 | 2 | 100000 | 500000 | 411945 | 88055 | 0 / 0 / 0 | 2217.0 |
| parallelism-1 | 1 | 100000 | 500000 | 47218 | 452782 | 0 / 0 / 0 | 2886.7 |

مجموع measurement:۳۷۵۰۰۰۰عرضه =۲۳۳۵۵۴۸موفق +۱۴۱۴۴۵۲رد مستقیم؛ Busy/Timeout صفر. **هر هشت مورد `REJECT_HEALTH` و شرط تزریق محلی `NOT_QUALIFIED` دارند**؛ حتی مورد۵۰هزار/ثانیه به‌علت رد مستقیم سالم نیست. هیچ PASS کارایی از exit=0 یا صفر ReplyError استخراج نشده است. P99های جدول از histogram۱۰۰ns و کران‌بالا هستند، نه ادعای quantile دقیق. موارد diagnostic-2/control-after/parallelism-2 به‌ترتیب۳/۷۲/۱۴عرضه پس از مرز measurement دارند؛ داده و slip آن‌ها محفوظ است.

### warmup، جدا از measurement

| capture | عرضه | موفق | رد مستقیم | Busy | Timeout / ReplyError |
|---|---:|---:|---:|---:|---:|
| control-before | 100000 | 63274 | 36717 | 9 | 0 / 0 |
| diagnostic-1 | 100000 | 74512 | 25488 | 0 | 0 / 0 |
| diagnostic-2 | 100000 | 50828 | 49172 | 0 | 0 / 0 |
| diagnostic-cpu | 100000 | 56211 | 43789 | 0 | 0 / 0 |
| diagnostic-50k | 50000 | 42416 | 7584 | 0 | 0 / 0 |
| control-after | 100000 | 57212 | 42788 | 0 | 0 / 0 |
| parallelism-2 | 100000 | 80594 | 19406 | 0 | 0 / 0 |
| parallelism-1 | 100000 | 8791 | 91209 | 0 | 0 / 0 |

مجموع warmup:۷۵۰۰۰۰عرضه =۴۳۳۸۳۸موفق +۳۱۶۱۵۳رد مستقیم +۹Busy. مقصد control-before نیز `SessionQueueFull=9/BusySent=9/BusyDropped=0` دارد. دیگر مقصدها این شمارنده‌های رد ورودی را صفر ثبت کردند. آمار نهایی نشست/صف/اعتبارها صفر است؛ این فقط پایان همین captureهاست، نه آزمون دوام/عدم نشت.

در کل۲۷۶۹۳۸۶Handler/Reply موفق دیده شد و هیچ ReplyError در raw هر دو فاز نبود. هر۱۲sidecar مربوط به۶capture ابزارگذاری‌شده، `CapacityTotal=ReturnTotal=0` و۱۲کلاس صفر دارند؛ truncation ندارند. این با raw تطبیق داده شد. به‌علت نبود خطا، هیچ زوج ID/خطا/snapshot/timeout طبیعی برای تشخیص علت ایجاد نشده است؛ کد joinِ فشار، نتیجهٔ خالی را صادقانه ثبت کرده است.

در هر measurement، یک گزارش close عمدی و یک گزارش با نیت نامعلوم ثبت شد؛ `ambiguous_disconnects` در مجموع۸ است. `unexpected_disconnects=0` را به حذف ابهام این گزارش‌ها تبدیل نکرده‌ایم. wrong/duplicate، خطای داخلی، mismatch هویت و درخواستِ بی‌نتیجه در داوری هر هشت مورد صفر است.

## اعتبارسنجی مستقل حسگر

۱. `TestR5ReplyDiagnosticCapture` تحت race، snapshot بدون تغییر accounting، mask ظرفیت، طبقه‌بندی خطا و محدودبودن نمونه‌ها با شمارندهٔ ادامه‌دار را آزمود؛ موفق، `ok .../internal/gofirst 1.014s`.

۲. پس از پایان بار شش‌گانه، در overlay جدا `overlay-path-test.json`، wrapper جدید `gofirst_path_test.go` زیرآزمون‌های موجود `TestPhase5StopResponseOpportunities/client/capacity` و `server/capacity` را اجرا کرد. خود آزمون محصول تغییر نکرد. این آزمون اتصالِ peer کنترل‌شده و سقف صریح یک قاب دارد: یک قاب درحال نوشتن، یک قاب queued، سپس Reply واقعاً `ErrCapacity` می‌دهد؛ فرصت پاسخ حفظ می‌شود و پس از تخلیه، پاسخ طبق آزمون موجود موفق است.

هر دو نقش پاس شدند؛ حسگر دقیقاً۲snapshot با `CapacityError=true`، `Mask=1`، `SessionFrames=SessionFrameLimit=1`، `QueueLength=1`، `Draining=true` و `UnbindSent=Closed=false` گرفت. `ReturnTotal=0` طبیعی است، زیرا این آزمون بستهٔ gofirst است، نه adapter R5. نتیجه `ok .../internal/gofirst 1.015s` است. این تست، تغییر default تولیدی به یک قاب، خطای طبیعی زیر بار یا هویت علت۶۷خطای تاریخی نیست. overlay اصلی و دو باینری capture بازنویسی نشدند.

## پروفایل و آنچه ثابت نمی‌کند

فقط diagnostic-cpu، CPU/mem native Go test از دو فرایند گرفت. خروجی CPU با `-nodecount=0 -nodefraction=0 -edgefraction=0` بدون pruning نگه‌داری شد:

- مبدأ:۱۴٫۰۵ثانیه نمونهٔ CPU؛ `internalIO` تجمعی۵٫۴۵s/۳۸٫۷۹٪، writer۴٫۰۰s/۲۸٫۴۷٪، `sharedClock.readNS`۳٫۰۸s/۲۱٫۹۲٪ و `Mutex.Lock`۱٫۰۹s/۷٫۷۶٪.
- مقصد:۸٫۰۹ثانیه نمونهٔ CPU؛ `internalIO`۳٫۵۴s/۴۳٫۷۶٪، writer۱٫۱۷s/۱۴٫۴۶٪ و `Mutex.Lock`۰٫۵۹s/۷٫۲۹٪.

این stackها هم‌پوشان‌اند و جمع درصدشان معنی سهم مستقل ندارد. درصد CPU، درصد زمان دیواری یا delay قفل نیست. این capture ReplyError ندارد؛ بنابراین پروفایل، گیرکردن writer در لحظهٔ خطای تاریخی یا علت انحصاری ردهای API را ثابت نمی‌کند. باینری native test/پروفایل/زمان اجرا با CLI کنترل متفاوت است؛ از تفاوت شمارش‌ها سود/زیان قطعی instrumentation یا بهبود runtime نتیجه‌گیری نشده است.

## شواهد ثابت و فرمان‌ها

۲۵۴ورودی Go/Python/build با snapshot پیش از تشخیص بایت‌به‌بایت برابرند؛ اثرانگشت snapshot تأییدشده:

`9533ea67f7603953dfea97d26b4219a500b52719dfad3decba1e6ab07efe9361`

۱۶فرایند همگی exit=0؛۱۷۳۰۸۱۸۳رخداد attempted=recorded؛ افت و write error صفر.۶۴فایل manifest/raw وابسته به۱۶نقش،۱۲sidecar و ابزار/log/profileها در ledger بررسی شدند؛ جمع اندازهٔ events/ready/resources برابر۱۱۰۸۱۰۹۸۲۵بایت است، نه فقط events.bin. ledger۱۴۸فایل را ثبت می‌کند. full make ci/race محصول این نوبت تکرار نشد؛ کد محصول تغییر نکرده و آزمون‌های تازه فقط حسگر موقت را سنجیده‌اند.

| شاهد | SHA-256 |
|---|---|
| CLI بدون overlay،۶۷۴۲۵۴۴بایت | `a673adac9819bc82a861cf1e5a945a815f14b29dee4901c6a2b80e61b1e25e45` |
| باینری diagnostic،۸۰۲۸۶۷۴بایت | `c1689e5be76d2bb95fe3a9d8bee00dec5691180ddbdae07a4b92fa881aadf429` |
| overlay.json | `bcc83a3f3555c967e8d9b0e1be7e39b2f920d03c3785186ddfaf89c033eba7f9` |
| result.json شش capture | `bbab60033e993723d0d94c8b46816104e02c03c71bedc1aaa63907523e62f937` |
| analysis.json شش capture | `85f219298bda719fdfa6e7c1c6e641d007bfc91695d4278d72665d9c2902aa4f` |
| pressure/result.json | `c19426a4264e2524a41f8aafea30934bd3db4864b57512d158992ed7973df967` |
| pressure/analysis.json | `379aa9bdee2f9cce7d7393cb6d19e46beb6a9ff0a97e267558eceaf551053b47` |
| overlay-test.log | `45442779356c972b6ebb8f0b4b8a543b007efa0e73f01174d903e6cb2d14a8e9` |
| overlay-real-path-test.log | `5d10bfeaed423c91815fa5fd7898b285442bd914ab2dc3f75bf2ecdafae8f4b0` |
| verification.json | `fd39833bc2a951b48bf512ba4bd6342ebed335dd0270e4552d8b7e23c4ce8789` |

پیش‌پرواز شش capture:۲۴۱۴۲۱۱۶۰۴۴۸بایت داده و۱۳۱۶۸۳۱۱۹۱۰۴بایت scratch آزاد؛ بودجهٔ raw محدود۱٫۲GB +۱۰GiB ذخیره. دو مورد اضافی:۲۴۰۵۳۸۲۵۱۲۶۴بایت داده،۱۳۱۶۷۱۹۷۷۹۸۴بایت scratch و بودجهٔ۴۰۰MB +۱۰GiB ذخیره. این مقدار مجوز/ظرفیت ماتریس کامل و دوام را ثابت نمی‌کند.

محیط ساخت آفلاین: Go1.27.4، `PATH=/usr/local/go/bin:$PATH`، `GOCACHE=/tmp/neta-go-gocache`، `GOWORK=off GOPROXY=off GOTOOLCHAIN=local`؛ میزبان مشترک Linux، بدون تنظیم affinity/governor/OS یا توقف برنامهٔ دیگران. تاریخ پوشه/گزارش روز محلی۲۹دسامبر است؛ timestampهای UTC captureها روز۲۸دسامبر هستند و بازنویسی نشده‌اند.

ساخت و تست helper اولیه، از ریشهٔ مخزن و با همان متغیرهای محیطی:

```bash
GOMAXPROCS=2 go test -race -overlay artifacts/r5-t1-reply-diagnose-20261229/overlay.json -run '^TestR5ReplyDiagnosticCapture$' -count=1 -timeout=60s ./internal/gofirst
```

```bash
GOMAXPROCS=6 go build -trimpath -o artifacts/r5-t1-reply-diagnose-20261229/r5-control ./cmd/r5
```

```bash
GOMAXPROCS=6 go test -c -overlay artifacts/r5-t1-reply-diagnose-20261229/overlay.json -o artifacts/r5-t1-reply-diagnose-20261229/r5-diagnostic.test ./cmd/r5
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-t1-reply-diagnose-20261229/capture.py
```

wrapper ابزارگذاری از `NETA_R5_DIAGNOSTIC_ARGS` با JSON آرگومان‌های CLI استفاده می‌کند؛ `NETA_R5_REPLY_DIAG_OUT` مسیر sidecar تازه با O_EXCL است. flags اصلی native: `-test.run=^TestT1ReplyDiagnosticRun$ -test.count=1 -test.timeout=90s`. فقط diagnostic-cpu، flags مستقل `-test.cpuprofile=...-{A,B}.cpu` و `-test.memprofile=...-{A,B}.mem` دارد. آرگومان سرور همان mode/sessions/rate/duration/warmup/drain/spin بالا با `--scope=single-host --role=server --address=127.0.0.1:0` است؛ client نشانی اعلان‌شده و role=client دارد. فرمان دقیق و پورت هر اجرا در result.json و config در manifest محفوظ‌اند؛ driver فقط child خودش را terminate و join می‌کند.

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-t1-reply-diagnose-20261229/analyze.py
```

```bash
GOMAXPROCS=2 go test -race -v -overlay artifacts/r5-t1-reply-diagnose-20261229/overlay-path-test.json -run '^TestR5ReplyDiagnosticRealCapacityPath$/(client|server)/capacity$' -count=1 -timeout=60s ./internal/gofirst
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-t1-reply-diagnose-20261229/pressure_capture.py
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-t1-reply-diagnose-20261229/join_pressure.py
```

```bash
python3 -I -B artifacts/r5-t1-reply-diagnose-20261229/verify.py
```

هر analyze، `scripts/qualification/r5_reconcile.py --a <A> --b <B> --output <fresh.json> --same-host-monotonic` را برای جفت‌هایش فراخواند؛ هر هشت exit=0 و `raw_acquisition.verified=true` دارند. verdict سلامت جدا و همگی رد است. ریشهٔ raw شش مورد `artifacts/r5-t1-reply-diag-{label}-20261229-{A,B}` و دو مورد فشار `artifacts/r5-t1-reply-pressure-parallelism-{2,1}-20261229-{A,B}` است.

فرمان‌ها سابقهٔ اجرای انجام‌شده‌اند، نه دستور بازنویسی فایل‌های موجود؛ برای تکرار باید پوشه، output و run-id تازه و preflight جدید انتخاب شود. `pressure_capture.py` و analyzeها نیز فایل‌های قبلی را بدون بررسی بازنویسی نکنند. artifacts/overlay/raw/binary همگی ignored و **فقط محلی** هستند؛ گزارش به‌تنهایی انتقال آن‌ها با Git را تضمین نمی‌کند. روی میزبان فاقد این بسته، overlay باید طبق مشخصات مشاهدهٔ بالا دوباره ساخته/اعتبارسنجی شود؛ هش دقیق نسخهٔ جدید جدا ثبت می‌شود.

## جمع‌بندی برای ادامه

- تشخیص این مطالعه تمام است، ولی مسئلهٔ علت خطاهای تاریخی باز است: **CAUSE_INCONCLUSIVE / NO_NATURAL_REPRODUCTION**.
- شرط فوری `ErrCapacity` در کد و آزمون واقعی روشن است: رد پیش از enqueue و بقای فرصت پاسخ. چون adapter آزمایشی فقط یک تلاش دارد، خطای بدون ارسال می‌تواند درخواست را بی‌پاسخ بگذارد؛ این توضیح مسیر ممکن است، نه اثبات رخداد همان علت در۶۷شناسهٔ تاریخی.
- شاهد فعلیِ شکست بار، ردهای مستقیم RequestAsync است؛ این‌ها با خطای Reply یکی نیستند و predicate ردشان در این مطالعه ابزارگذاری نشده است. سهم Pending/output/async/reservation از raw کلی قابل استخراج قطعی نیست.
- پروفایل به‌تنهایی مجوز batching، افزایش صف/credit، retry یا تغییر timeout نمی‌دهد. برای انتساب قطعی، نوع خطا و وضعیت هم‌زمان همان رخداد لازم است؛ تکرار بدون آن یا جایگزین‌کردن نتایج قبلی با اجرای بهتر قابل قبول نیست.
- این گزارش و TASKS/HANDOFF وضعیت باز را حفظ می‌کنند؛ هیچ معیار عددی پذیرش، baseline، SLA یا ردیف کامل R5 بسته نشده است.
