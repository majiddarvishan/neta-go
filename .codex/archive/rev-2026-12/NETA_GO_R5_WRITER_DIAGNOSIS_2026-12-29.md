# R5 — تشخیص writer پس از اصلاح IO، 2026-12-29

**وضعیت زیرکار:** `DONE_LOCAL_WRITER_CAUSE_EVIDENCE / FIX_NOT_APPLIED / NOT_QUALIFIED`  
**مجوز:** دستور «تشخیص writer»، [DECISION_LOG §121](../../DECISION_LOG.md). این درخواست مجوز بهینه‌سازی تولیدی، افزایش سقف، batching یا retry نیست.

## نتیجهٔ اصلی

- در این نوبت **820 ReplyError دارای مشاهدهٔ نوع**، شامل 205 warmup و 615 measurement، همگی `ErrCapacity` از **سقف قاب خروجی نشست، 256/256** بودند. شش شرط ظرفیت مستقلاً از snapshot بازحساب شد؛ همه `mask=1`، نه سقف بایت/مالک/ApplicationBytes. نوع، token sequence و ظرفیت با raw مقصد، سپس ID/session/phase/direction با Timeout مبدأ تطبیق دقیق دارند. نمونه‌ها truncate نشده‌اند.
- Reply پیش از encode/enqueue رد می‌شود؛ echo ابزار فقط یک تلاش دارد و retry یا Busy جایگزین نمی‌فرستد. بنابراین این 820 پاسخ اصلاً وارد writer نشده‌اند و درخواست‌های متناظر پس از مهلت 30s به Timeout می‌رسند. این زنجیره از هویت رخدادها ثابت شده، نه برابری تعدادها.
- در دو اجرای مشاهدهٔ پُرتواتر، 318 از 361 رد داخل بازهٔ یک Write عادیِ هنوز پایان‌ثبت‌نشده دیده شدند و 43 مورد بیرون آن بودند. سن سر صف در این ردها 1.041 تا 2.007ms بود. **همهٔ ردها را نمی‌توان به یک Write طولانی، یک mutex یا kernel blocking انحصاری نسبت داد.**
- در دو اجرای sparse اصلیِ 100k/s، میانگین قاب موفق از انتخاب writer تا پایان آزادسازی/اعلان در مبدأ 9.542/9.938µs و مقصد 8.700/8.956µs بود؛ بازهٔ فراخوانی Write حدود 6.8–7.1µs از آن را اشغال کرد. در پروفایل تازه، `syscall.write` حدود 79.4%/82.6% CPU تجمعی مسیر writer مبدأ/مقصد بود. هزینهٔ ثابت نوشتن تک‌قابی بخش غالب کارِ سرویس writer است؛ انتظار صف و burst نیز مهم‌اند.
- کنترل‌های **بدون حسگر** هم ReplyError داشتند: CLI-a=169، native-off=32 و CLI-b=465 در مجموع دو فاز. این **666 خطای تازه فاقد نوع/snapshot** هستند؛ علت دقیقشان از 820 رخداد ابزارگذاری‌شده یا از 668 رخداد مطالعهٔ قبلی بازسازی نشده است.
- محصول تغییر نکرد: تمام **269 ورودی** نهایی §120 برابر ماندند. این تشخیص اصلاح writer یا پذیرش R5 نیست. GF-602/603 کامل `OPEN`، دو میزبان 10Gb/s در `BACKLOG`، GF-604 در `HOLD` و Performance Gate همچنان `DISABLED` هستند.

## 1. مبنا، دامنه و ثبات

HEAD مشاهده‌شده `b0562cf242ba97250d2d3bb00f26ae875574cda0` روی شاخهٔ `docs/go-first-design-20261223` است، **همراه تغییرات کامیت‌نشدهٔ reader/handoff و مستندات قبلی**. HEAD به‌تنهایی شناسهٔ source آزموده‌شده نیست. اثر union کامل ورودی‌ها:

```text
269 inputs: 8b4b98dcdaecbf2aa8019a14883ab4947bcc2978a105cb3afa227f0bb72da9aa
```

[ورودی‌های قبل](../../../artifacts/r5-writer-diagnose-20261229/inputs-before.json)، [هویت build](../../../artifacts/r5-writer-diagnose-20261229/builds.json) و [اثبات بازساخت](../../../artifacts/r5-writer-diagnose-20261229/build-identity.json) محفوظ‌اند. باینری‌های native و race پس از capture از همان overlay دوباره ساخته و **بایت‌به‌بایت برابر** شدند؛ 12 ورودی ابزارگذاری/build نیز hash دارند. چهار گزارش §117–120 و تمام 262 فایل ledger نهایی IO مستقلاً دوباره تأیید شدند.

هیچ production Go، API، facade، wire، default، سقف، lifetime credit، timeout، SendState، Busy، retry، اولویت writer، batching یا مرز D-041 در این نوبت تغییر نکرد. تغییر قبلی §120 پاک یا بازگردانده نشد. هیچ کامیت، پوش، PR، merge، تگ، انتشار یا OS tuning انجام/مجاز نشد.

## 2. مشاهدهٔ موقت و معنای زمان‌ها

فقط [overlay](../../../artifacts/r5-writer-diagnose-20261229/overlay.json) و [patch مشاهده](../../../artifacts/r5-writer-diagnose-20261229/instrumentation.patch) استفاده شد. سه جایگزینی عبارت‌اند از `message_output.go`، `bind_transport.go` و adapter موقت `endpoint_candidate.go`؛ helper/testها مجازی‌اند. reader، dispatcher و layout ساختارهای runtime جایگزین نشده‌اند.

نقاط اصلی در source واقعی:

- [کنترل ظرفیت](../../../internal/gofirst/message_output.go:113)، [قبول قاب](../../../internal/gofirst/message_output.go:135) و [آزادسازی](../../../internal/gofirst/message_output.go:147): اعتبار قاب/بایت صف هنگام انتخاب آزاد می‌شود، اما `ApplicationBytes` و storage تا پایان استفادهٔ writer باقی می‌ماند.
- [Reply](../../../internal/gofirst/message_output.go:211): snapshot شکست کنترل ظرفیت زیر همان entry→owner locks و قبل از برگشت خطا است؛ مشاهدهٔ جداگانهٔ خطای برگشتی، خطاهای قبل از این شاخه را نیز طبقه‌بندی می‌کند.
- [writer](../../../internal/gofirst/message_output.go:310)، [writeBind](../../../internal/gofirst/bind_transport.go:34) و [internalIO](../../../internal/gofirst/message_internal.go:143): سیاست short-write، no-progress، خطا/بستن، deadline و مرز containment ثابت است.
- [echo](../../../internal/r5/endpoint_candidate.go:36): همان یک Reply، با همان payload/status و همان خطای برگشتی؛ حسگر فقط پس از برگشت ناموفق ثبت می‌کند.

زمان‌های اضافه فقط `time.Since(epoch)` در **همان فرایند** هستند. هیچ timestamp اضافهٔ Go از timestamp فرایند دیگر یا raw کم نشده است. raw مستقل، Linux `CLOCK_MONOTONIC` مشترک با boot ID و time namespace برابر دارد؛ `MonoNS=WallNS` برای تمام رکوردها بررسی شد. WallNS قدیمی sidecar فقط Unix debug است؛ PTP، `clock.csv` جعلی، RTT/2 یا UTC به جای span به کار نرفت.

تعریف spanها:

1. `queue_residence`: پس از پذیرش و شارژ تا انتخاب قاب، قبل از release اعتبار صف؛ نه زمان قبل از admission/encoding.
2. `internal_io_setup`: ورود internalIO، قفل/بررسی/ثبت مسئولیت، checkpoint و scheduling؛ نه صرفاً انتظار mutex.
3. `write_call_bracket`: بازهٔ اطراف `conn.Write`؛ شامل publication/CAS حسگر، فراخوانی و scheduling نیز هست، **نه زمان خالص syscall یا kernel blocking**.
4. teardown داخلی، مسیر تا اخذ قفل‌های پس از IO، آزادسازی storage، سپس signal/unlock، جدا ثبت شده‌اند. marker پایان clear-deadline به‌تنهایی موفقیت آن call را ثابت نمی‌کند؛ outcome و کامل‌بودن زنجیره نیز بررسی شد.

helper فقط phaseهای 1/2، session0، direction0 و payload شناخته‌شدهٔ R5 را می‌بیند. هر phase حداکثر 512 slot با stride حداقل 1024 دارد؛ شناسه‌های خارج پنجره unsampled می‌مانند. جدول‌های global صرفاً برای **T/1، یک writer داده و یک role در هر فرایند** معتبرند؛ نتیجه به چند writer تعمیم داده نشده است.

حافظهٔ ثابت spanها 331776 بایت است. `FixedActivityBytes=40` فقط publication جاری را می‌شمارد؛ ring زمان صف جداگانه 16384 بایت است و حذف آن از جمع مجاز نیست. دو آرایهٔ شکست، هر کدام حداکثر 8192 نمونه، first-N مشترک دو فازند؛ counter ادامه دارد ولی detail بیشتر نگه داشته نمی‌شود. متن خطا حداکثر 256 بایت clone می‌شود. در این captureها هیچ نمونهٔ شکست به سقف نرسید. تخصیص محدود report/JSON پس از run، علاوه بر storage نگهداری‌شده است؛ ادعای RSS یا سربار پذیرفته‌شده نداریم.

[بازبینی مستقل مشاهده](../../../artifacts/r5-writer-diagnose-20261229/observer-review.md) تغییر رفتار معمول writer/قفل/credit را نیافت، اما محدودیت‌ها را ثبت کرد: Coherent فقط publication غیرپاره را مشخص می‌کند، نه هم‌زمانی با timestamp ظرفیت؛ EndNS مثبت به معنی idle نیست؛ control write دیده نمی‌شود؛ panic در Write می‌تواند end hook را رد کند و activity ظاهراً باز بماند. **هر incident/containment یا span ناقص، تفسیر activity عادی را نامعتبر می‌کند.** در دادهٔ این اجرا internal-error و span ناقص صفر و Stop/WaitCallbacks موفق بودند.

## 3. آزمون و کنترل

Go 1.27.4، build آفلاین با `GOWORK=off GOPROXY=off GOTOOLCHAIN=local` و `GOCACHE=/tmp/neta-go-gocache` استفاده شد. آزمون‌ها با GOMAXPROCS=2، main probeها با GOMAXPROCS=6 برای هر فرایند بودند.

| آزمون تازه | اصلی | برگ | نتیجه |
|---|---:|---:|---|
| bounds/short-write/zero-progress/n+error و ثبت bounded شکست، با race | 3 | 4 | PASS، بدون fail/skip |
| مسیر واقعی Reply ردشده، با race؛ 2 رد کنترل‌شده | 1 | 14 | PASS، بدون fail/skip |
| مسیرهای Phase3/4/5 و reader/buffer/handoff، با race | 94 | 730 | PASS، بدون fail/skip |
| TCP واقعی native-race، rate1000، warmup100ms، measure200ms | — | — | هر 300 درخواست موفق؛ هر دو span فازها/roleها کامل |

[builds.json](../../../artifacts/r5-writer-diagnose-20261229/builds.json)، [sensor log](../../../artifacts/r5-writer-diagnose-20261229/sensor-race-v2.jsonl)، [real path](../../../artifacts/r5-writer-diagnose-20261229/real-reply-race.jsonl)، [focused race](../../../artifacts/r5-writer-diagnose-20261229/paths-race.jsonl) و [smoke audit](../../../artifacts/r5-writer-diagnose-20261229/smoke-writer-audit.json) شاهدند. smoke تأیید عملکرد حسگر است، نه پذیرش نرخ/محیط.

در preflight اولیه، جایگزینی متنی کنترل ظرفیت به دو تابع می‌خورد؛ guard تولید overlay متوقف شد. محدوده به `respond` محدود و اصلاح شد. log نخستِ build اجرا‌نشده/overlay ناموجود محفوظ است؛ این شکست تست runtime نبود. هیچ assertion تولیدی برای عبور این خطا ضعیف نشد.

`make ci` کامل این نوبت تکرار نشد؛ شواهد کامل §120 برای ورودی‌های محصولِ دقیقاً برابر محفوظ است، نه به عنوان اجرای CI تازه. review فقط خواندنی و بدون build/test/load بود؛ reconciliation، pprof و بازساخت پس از پایان تمام بار انجام شدند.

## 4. پروتکل کوتاه و نتیجهٔ تمام mainها

11 capture **متوالی**، loopback، modeT، یک نشست، payload1024، Async، warmup1s، measurement5s، drain≤35s، RequestTimeout30s و spin100µs. ترتیب CLI/sparse/activity/native-off/activity/sparse، سپس stride4096، دو کنترل50k، CPU و CLI پایانی محفوظ است. [فرمان‌ها و ترتیب](../../../artifacts/r5-writer-diagnose-20261229/result.json)؛ [runner](../../../artifacts/r5-writer-diagnose-20261229/capture.py). بار خارجی، affinity/governor/OS tuning یا توقف برنامهٔ دیگران انجام نشد. میزبان مشترک بود و dedicated/کم‌نویز بودن ثابت نشده است.

هر سطر measurement پنج‌ثانیه‌ای است؛ 500000 عرضه جز دو 50k با 250000 عرضه. ستون P99 از مرتب‌سازی کامل raw است، نه histogram محدود 10ms:

| capture | موفق | رد مستقیم | Busy | Timeout | P99 lag (ns) |
|---|---:|---:|---:|---:|---:|
| cli-a | 485158 | 14627 | 46 | 169 | 459751 |
| sparse-a | 497573 | 2416 | 0 | 11 | 358656 |
| active-a | 481779 | 17931 | 49 | 241 | 53878949 |
| native-off | 498593 | 1375 | 0 | 32 | 318854 |
| active-b | 497590 | 2317 | 0 | 93 | 369209 |
| sparse-b | 490619 | 9381 | 0 | 0 | 452139 |
| stride4096 | 489695 | 10167 | 0 | 138 | 58057466 |
| sparse-50k | 249929 | 71 | 0 | 0 | 213785 |
| active-50k | 250000 | 0 | 0 | 0 | 189943 |
| cpu-sparse | 499056 | 812 | 0 | 132 | 334278 |
| cli-b | 479579 | 20165 | 0 | 256 | 76985198 |

جمع measurement: **5000000 = 4919571 موفق + 79262 رد + 95 Busy + 1072 Timeout**. ده root=`REJECT_HEALTH`؛ active-50k فقط در measurement و warmup سلامت دارد و root=`INCONCLUSIVE` است. هر 11 شرط محلی مولد `NOT_QUALIFIED`: P99 حتی در active-50k برابر189943ns و بیشتر از100000ns است. همهٔ ثانیه‌های اندازه‌گیری در محدودهٔ 1% نرخ هدف بودند؛ این، P99 نامعتبر را جبران نمی‌کند. late offer در active-b یک مورد با slip6ns و sparse-b یازده مورد با slip35111ns بود؛ سایر slipها صفرند. histogram برای سه P99 بالای10ms مقدار bounded نداشت؛ عدد دقیق raw جای آن نشسته و هیچ مقدار حذف نشده است.

خروجی معیارهای reconciler به صورت محافظه‌کارانه `environment_admitted=false`، `generator_120k_qualified=false` و `open_loop=false` باقی می‌ماند ([source](../../../scripts/qualification/r5_reconcile.py:925)). طرح زمان‌بندی مطلق ابزار تغییر نکرده، اما از این probeها تأیید formal open-loop/مولد یا lab ساخته نشده است.

warmup جداگانه:

| capture | موفق | رد مستقیم | Busy | Timeout |
|---|---:|---:|---:|---:|
| cli-a | 100000 | 0 | 0 | 0 |
| sparse-a | 96917 | 3083 | 0 | 0 |
| active-a | 91632 | 8341 | 0 | 27 |
| native-off | 84336 | 15664 | 0 | 0 |
| active-b | 81100 | 18900 | 0 | 0 |
| sparse-b | 99412 | 588 | 0 | 0 |
| stride4096 | 99612 | 210 | 0 | 178 |
| sparse-50k | 50000 | 0 | 0 | 0 |
| active-50k | 50000 | 0 | 0 | 0 |
| cpu-sparse | 78539 | 21461 | 0 | 0 |
| cli-b | 80564 | 19227 | 0 | 209 |

جمع warmup: **1000000 = 912112 موفق + 87474 رد + 414 Timeout**؛ Busy صفر. drain خطاهای warmup می‌تواند حدود30s فاصلهٔ سرد پیش از measurement بسازد؛ اثر آن حذف یا یکسان فرض نشده است. تعداد خطا بین controls/stride/activity یکنواخت نیست، بنابراین اختلاف captureها برآورد سربار خالص و causal effect حسگر نیست.

در measurement، 11 close عمدی و 11 close با طبقهٔ ambiguity حفظ شدند؛ unexpected=0 به معنای حذف ambiguity نیست. wrong، duplicate، mismatch، internal-error، unclassified، unoffered و without-result صفر بودند.

## 5. انتظار صف و هزینهٔ سرویس writer

جدول زیر **فقط نمونه‌های موفق measurement** را نشان می‌دهد. هر role در مجموع 3586 رکورد دو فاز و 3026 نمونهٔ موفق measurement داشت. در هر قاب ثبت‌شدهٔ این probeها یک Write کاملِ1034بایتی، بدون short-write یا خطای Write ثبت شد؛ این نتیجهٔ نمونه‌هاست، نه شمارش همهٔ syscallهای unsampled.

واحد میانگین‌ها µs است. «خدمت» انتخاب تا پایان release/signal/unlock است؛ «Write» همان bracket دارای سربار مشاهده و scheduling است.

| capture | role | n | صف mean | صف P99 | خدمت mean | Write mean | setup mean | teardown mean |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| sparse-a | A | 484 | 328.387 | 2469.237 | 9.542 | 6.878 | 0.376 | 0.596 |
| sparse-a | B | 484 | 83.777 | 582.574 | 8.700 | 6.960 | 0.153 | 0.273 |
| active-a | A | 478 | 430.930 | 3788.476 | 10.220 | 7.291 | 0.216 | 0.827 |
| active-a | B | 478 | 111.888 | 1037.741 | 9.063 | 7.242 | 0.233 | 0.311 |
| active-b | A | 486 | 324.045 | 2733.529 | 9.122 | 6.593 | 0.186 | 0.555 |
| active-b | B | 486 | 96.022 | 1179.947 | 8.631 | 6.870 | 0.325 | 0.253 |
| sparse-b | A | 479 | 734.672 | 3174.489 | 9.938 | 6.822 | 0.219 | 0.970 |
| sparse-b | B | 479 | 80.942 | 701.897 | 8.956 | 7.065 | 0.177 | 0.315 |
| stride4096 | A | 120 | 311.373 | 2729.969 | 10.269 | 7.163 | 0.230 | 1.219 |
| stride4096 | B | 120 | 79.328 | 589.205 | 9.687 | 7.485 | 0.260 | 0.558 |
| sparse-50k | A | 245 | 164.344 | 3258.933 | 13.141 | 9.811 | 0.220 | 0.965 |
| sparse-50k | B | 245 | 67.375 | 774.594 | 13.394 | 10.834 | 0.268 | 0.388 |
| active-50k | A | 245 | 98.519 | 1885.657 | 12.986 | 9.866 | 0.372 | 0.468 |
| active-50k | B | 245 | 45.507 | 407.892 | 11.931 | 9.647 | 0.208 | 0.302 |
| cpu-sparse | A | 489 | 290.324 | 2639.857 | 9.620 | 6.755 | 0.207 | 0.949 |
| cpu-sparse | B | 489 | 78.322 | 566.748 | 9.109 | 7.170 | 0.243 | 0.285 |

[writer-audit.json](../../../artifacts/r5-writer-diagnose-20261229/writer-audit.json) همهٔ اجزا، P50/P99/max، occupancy و cohortها را نگه می‌دارد. مسیر تا قفل entry پس از IO در دو sparse اصلیِ مبدأ میانگین0.351/0.657µs و تا قفل owner برابر0.093/0.090µs بود؛ در مقصد0.180/0.199 و0.062/0.065µs. اینها شامل mark و کد بین نقاط نیز هستند، نه mutex wait خالص.

در نرخ100k فاصلهٔ هدف هر درخواست10µs است. هزینهٔ سرویس نمونه‌های writer نسبت به این فاصله حاشیهٔ کمی دارد، ولی **از میانگین نمونهٔ دوره‌ای، سقف قطعی throughput محاسبه نشده است**. صف شامل کار قاب‌های قبل، IO، قفل، scheduling و burst است. سربار writer تنها مؤلفهٔ latency کل نیست؛ مخصوصاً صف مبدأ در این captureها بزرگ‌تر از صف پاسخ مقصد است.

برای cross-check مستقل، mean کل موفق‌های raw در sparse-a برابر Offer→Handler=425.880µs، Handler→Reply-return=2.211µs، Reply-return→Completion=243.118µs و Offer→Completion=671.209µs بود؛ در sparse-b به ترتیب809.542،2.280،219.509 و1031.330µs. raw همهٔ موفق‌هاست، نه cohort sparse، و با میانگین spanها برای ادعای تجزیهٔ کامل یک جمع واحد مخلوط نشده است. این intervalها تاخیر خالص شبکه یا پذیرش one-way SLA نیستند.

## 6. snapshot شکست و وقفهٔ writer

تمام820 snapshot دارای PayloadBytes1024، Mask1 و SessionFrames=256/SessionFrameLimit256 بودند. بیت‌های owner/queue-byte/application-byte صفرند. نوع خطا `*errors.errorString`، کلاس `capacity` و متن `neta: capacity exhausted` بود. نمونهٔ capacity با connection/sequence همان فرایند به خطای API و raw مقصد متصل شد؛ connection ID دو فرایند با هم مقایسه نشده است.

مشاهدهٔ پُرتواتر علاوه بر sparse، شروع/پایان هر Write عادی شناخته‌شده و زمان enqueue با ring برچسب‌دار را نگه می‌دارد؛ این variant سربار بیشتری دارد:

| capture، دو فاز | رد نوع‌دار | داخل bracket عادی | بیرون bracket عادی | سن سر صف min–max (µs) | سن bracket باز max (µs) |
|---|---:|---:|---:|---:|---:|
| active-a | 268 | 246 | 22 | 1040.781–2006.582 | 1316.313 |
| active-b | 93 | 72 | 21 | 1091.326–1460.225 | 142.624 |

همهٔ publicationهای این ردها coherent بودند و دادهٔ changed/incoherent کنار گذاشته‌شده نداشتیم. با این حال MonoNS قبل از peek است؛ تفسیر از موقعیت Start/End نسبت به آن استفاده می‌کند، نه صرفاً پرچم Coherent. 43 مورد بیرون bracket می‌توانند بین نوشتن‌ها، در setup/teardown، پس‌قفل، scheduling یا کنترل باشند؛ **idle یا یک محل قفل انحصاری اثبات نشده است**. active-a نیز49Busy دارد؛ observer control/bodyless Busy را به عنوان Write عادی نمی‌شمارد.

نمونهٔ دقیق active-a، ID220008/phase2/session0/direction0: خطای Reply در مقصد connection1/sequence299743، صف256قاب با head299425 و tail299680. Write عادی sequence299424 مربوط به ID219621 هنوز end نداشت؛ عمر bracket=1316313ns و عمر سر صف=1532323ns بود. SessionQueueBytes=264704 در مقابل4194304 و ApplicationBytes=266772 در مقابل16777216 بود؛ محدودیت قاب، نه بایت، برقرار بود. همان ID220008 در raw مبدأ Timeout شد. این شاهد توقف پیشرفت در یک bracket دارای scheduling/مشاهده نیز هست، نه اثبات بلوکه‌بودن kernel به مدت دقیق1.316ms.

جمع جدید raw: **1486 Timeout همگی یک Handler و یک ReplyError همان هویت دارند**؛ 820 نوع‌دار و666 کنترل فاقد نوع. 95Busy measurement هیچ Handler/ReplyError ندارند. اینها به هم یا به کلاس‌های بدون Handler تاریخی نسبت داده نشده‌اند. [audit هویتی و تمام snapshotها](../../../artifacts/r5-writer-diagnose-20261229/writer-audit.json).

## 7. burst مستقل از ساعت Go

[burst-audit](../../../artifacts/r5-writer-diagnose-20261229/burst-audit.json) فقط raw ساعت مشترک را برای شمارش پنجره‌های `(t−width,t]` به کار می‌برد. target100k/s معادل100درخواست در1ms است، نه تضمین نبود burst زیرثانیه‌ای.

| capture صد‌هزار | اوج Offer در1ms | اوج API return پذیرفته در1ms | اوج Handler در1ms |
|---|---:|---:|---:|
| cli-a | 208 | 208 | 382 |
| sparse-a | 209 | 203 | 257 |
| active-a | 339 | 256 | 273 |
| native-off | 179 | 166 | 244 |
| active-b | 276 | 252 | 245 |
| sparse-b | 229 | 229 | 235 |
| stride4096 | 528 | 216 | 256 |
| cpu-sparse | 207 | 201 | 214 |
| cli-b | 565 | 191 | 265 |

در169 خطای measurementِ CLI-a بدون حسگر، میانگین Handlerهای1ms پیش از Handler همان درخواست333.586 بود؛ Offerهای1ms پیش از Offer آن125.811 و API returnهای پذیرفتهٔ1ms پیش از Handler آن105.018 بودند. این شاهد burst در تحویل/تخلیه نیز هست، **نه اینکه تمام فشار صرفاً از catch-up مولد باشد**. در cpu-sparse، Handler همین پنجره برای132 خطا میانگین101.947 بود؛ الزاماً هر رد با burst بیش از256 پیام در1ms همراه نیست. backlog قبلی و سرعت/وقفهٔ writer نیز اهمیت دارند. پنجره‌های مرحله‌های مختلف در زمان‌های یکسان قرار ندارند و شمارششان از هم کم نشده است.

## 8. پروفایل CPU تازه

[پروفایل A](../../../artifacts/r5-writer-diagnose-20261229/cpu-sparse-A.cpu)، [پروفایل B](../../../artifacts/r5-writer-diagnose-20261229/cpu-sparse-B.cpu) و خروجی‌های [A بدون pruning](../../../artifacts/r5-writer-diagnose-20261229/cpu-sparse-A.all-unfiltered-cum.txt)/[B بدون pruning](../../../artifacts/r5-writer-diagnose-20261229/cpu-sparse-B.all-unfiltered-cum.txt) محفوظ‌اند. جدول CPU تجمعی برحسب ثانیه است؛ stackهای nested **قابل جمع با هم نیستند**:

| مؤلفه | A | B |
|---|---:|---:|
| کل نمونهٔ CPU | 15.25 | 11.32 |
| writeMessages | 4.71 | 5.17 |
| writeBind | 3.84 | 4.33 |
| syscall.write | 3.74 | 4.27 |
| readMessages | 2.64 | 2.38 |
| syscall.read | 0.95 | 1.10 |
| Mutex.Lock، تمام مسیرهای فرایند | 1.64 | 0.73 |
| SetWriteDeadline | 0.13 | 0.18 |

wall پروفایل35.89/36.17s شامل drain Timeout است؛ CPU و wall از هم کم نشده‌اند. پروفایل sparse ابزارگذاری‌شده است و سربار را نیز شامل می‌شود. سهم غالب syscall.write و نمونهٔ یک Write برای هر قاب، جهت هزینهٔ ثابت writer را نشان می‌دهد؛ هیچ syscall-count سراسری برای همهٔ قاب‌ها یا انحصار علت یک pause از pprof ادعا نشده است.

## 9. ledger، فرمان‌ها و بازتولید

[verification.json](../../../artifacts/r5-writer-diagnose-20261229/verification.json): **237 فایل** با digest نهایی و بازهش مستقل تمام237مورد؛ 24 فرایند exit0، شامل22main و2smoke؛ **29501126 رخداد** attempted=recorded، بدون drop/write-error؛ events/ready/resources مجموع1890403423بایت. متن گزارش و فایل بررسی نهایی مستندات در ledger خام نیستند تا چرخهٔ hash ساخته نشود.

| ورودی/خروجی | SHA-256 |
|---|---|
| control CLI فعلی §120 | `afac351063cee7eba8767714b5deacf5bd0896703cc3d2695ee48d7e50b1c255` |
| native مشاهده | `6922152ed5abc5932feddb7ce665c1ed3561bcfd33bff03eb74783a89206881d` |
| native-race مشاهده | `2505fe3338ca64911222183269304b4f951c6914122adba8194dc8555c1256e3` |
| ledger نهایی | `bce2116d7a63a736d1aee8f60a1fc8cb54a9afba3905e29db28e722e8beebb7e` |
| تحلیل raw | `a89c4ac08116b1e49a79cfb4d7966979b9bdf5bba3e6ed3f9c56dc1f219d4c9c` |
| audit writer/خطا | `278a0a90ee62e5bb3285b286deccc1d37ae65bbc5f0573ee981c8585736afb0d` |
| audit burst | `71d2b6d3a548da854fec995ce75f853a4da8f0f6bc242ff89e7f7939792c6ed4` |
| هویت بازساخت | `3ad47cc88ecab88a9ed4a7fb6ed9b4ef8b44303b4e567a1875bf18a90c2ec285` |

فرمان‌های اجرا با آرگومان دقیق هر role در result.json و recipe حسگر در prepare_overlay.py ثبت شده‌اند. نمونهٔ فرمان‌های آزموده‌شده از ریشه، با محیط Go آفلاین بالا:

```bash
NETA_R5_WRITER_DIAG=1 NETA_R5_WRITER_ACTIVITY=1 go test -json -race -count=1 -timeout=90s -overlay artifacts/r5-writer-diagnose-20261229/overlay.json -run '^(TestR5WriterSensor.*|TestR5ReplyDiagnosticCapture)$' ./internal/gofirst
```

```bash
NETA_R5_WRITER_DIAG=1 NETA_R5_WRITER_ACTIVITY=1 go test -json -race -count=1 -timeout=90s -overlay artifacts/r5-writer-diagnose-20261229/overlay.json -run '^TestR5ReplyDiagnosticRealCapacityPath$' ./internal/gofirst
```

```bash
NETA_R5_WRITER_DIAG=1 NETA_R5_WRITER_ACTIVITY=1 go test -json -race -count=1 -timeout=180s -overlay artifacts/r5-writer-diagnose-20261229/overlay.json -run '^Test(Phase3|Phase4|Phase5|MessageReader|MessageReadBuffer|MessageWorker)' ./internal/gofirst
```

```bash
go tool pprof -top -cum -nodecount=0 -nodefraction=0 -edgefraction=0 artifacts/r5-writer-diagnose-20261229/r5-writer.test artifacts/r5-writer-diagnose-20261229/cpu-sparse-B.cpu
```

capture.py/analyze.py/writer_audit.py/burst_audit.py/verify.py با `python3 -I -B` اجرا شدند. این فایل‌ها عمداً موجودیت خروجی تازه می‌خواهند؛ **برای تکرار، workspace/run-id/output تازه بسازید، نه حذف یا overwrite این شواهد**. overlay مسیر مطلق محلی دارد و باید در محیط مقصد از source همسان بازتولید و بررسی شود؛ کپیِ کور overlay قابل حمل نیست. باینری، raw، helper و profileها ignored و محلی‌اند؛ وجود لینک در Git انتقال این فایل‌ها را تضمین نمی‌کند. بدون این بسته و source برابر، بازپخش عددی کامل از checkout تنها ممکن نیست. هیچ artifact به زور وارد Git نشده است.

## 10. نتیجهٔ قابل اقدام و مرز پذیرش

شکست پاسخ در820 رخداد جدید مشخص است: محدودیت قاب پاسخ پیش از enqueue، در کنار writer تک‌قابی با هزینهٔ ثابت بالا و فشار/وقفهٔ تحویل، نه پرشدن بودجهٔ بایت پاسخ یا اجرای completion مبدأ. شواهد تازه، کاهش سربار ثابت writer را مسیر منطقی بررسی اصلاح می‌کند؛ افزایش سقف یا retry فقط با این تشخیص توجیه/مجاز نشده است.

هر اصلاح بعدی باید مجوز جدا، حد کراندار، deadline مطلق از مسئولیت writer، اولویت control/BusyBurst، حفظ SendState و credit تا پایان استفاده و مرزهای D-041 را داشته باشد. این گزارش آن اصلاح را پیاده نکرده است. سربار حسگر، محیط مشترک و timing نامعتبر مولد مانع ادعای ظرفیت نهایی یا علیت انحصاری‌اند. نوع666خطای کنترل این نوبت، 668خطای §120 و67قدیمی بازسازی نشده؛ کلاس‌های تاریخی بدون Handler نیز با دادهٔ جدید بسته نشده‌اند.

زیرکار تشخیص writer تمام است، نه parent خطای Reply، نه full R5/Phase6. ماتریس75اجرا، دوام720m-request، دو میزبان10Gb/s و SLA یک‌طرفه در این نوبت اجرا/پذیرفته نشده‌اند. GF-602/603 کامل `OPEN`، GF-604 `HOLD`، 10Gb/s `BACKLOG` و Performance Gate `DISABLED` می‌مانند.
