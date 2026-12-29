# R5 — علت‌یابی رد مستقیم درخواست‌ها

تاریخ محلی:۲۰۲۶-۱۲-۲۹؛ مجوز DECISION_LOG §118؛ مبنا HEAD=`b0562cf242ba97250d2d3bb00f26ae875574cda0` روی `docs/go-first-design-20261223`، با تمام مستندات کامیت‌نشدهٔ بررسی Reply محفوظ.

## نتیجه

**علت فوری رد پذیرش در اجراهای ابزارگذاری‌شده مشخص شد؛ fix تولیدی اعمال نشده است.**

- در دو تکرار T/۱ با نرخ۱۰۰هزار/ثانیه، از۴۱۰۲۱۷ردِ measurement،۲۱۴۶۵۳بار Pending و AsyncSlots هر دو۵۱۲بودند؛ شرط Pending زودتر خطا را برگرداند.۱۹۵۴۵۵بار فقط AsyncSlots پر بود؛۱۰۹بار سقف قاب خروجی علت رد بود. بنابراین در۹۹٫۹۷۳٪این ردها AsyncSlots به۵۱۲رسیده بود؛ صف خروجی علت غالب نبود.
- در P/۱ و M/۱، همهٔ۴۶۹۰۰۱رد measurement ناشی از شرط **ResponseBytes نشست** بودند: رزرو درخواست تازه۱MiB و بودجه۶۴MiB است. این معادل ظرفیت حدود۶۴رزرو کامل است، نه الزاماً سقف دقیق تعداد Asyncهای زنده؛ اعتبار پاسخ پس از خواندن header می‌تواند کوچک شود.
- همهٔ۱۰۶۹۷۴۷ردِ دو فاز در شش capture ابزارگذاری‌شده، در API با `ErrCapacity` و در نقطهٔ بررسی ظرفیت دیده شدند؛ شمارش کامل با raw برابر است.۵۱۲۰نمونهٔ هویتی نیز API/ظرفیت/Offer/Reject را تطبیق دادند و رخداد مقصد یا completion نداشتند.
- این، تشخیص رفتار bounded پذیرش است، نه اثبات باگ در خود قرارداد ظرفیت. علت کندی تخلیهٔ کل مسیر درخواست/پاسخ هنوز به‌صورت انحصاری به writer، reader، قفل یا callback نسبت داده نشده است. افزایش کور Pending یا صف، یا آزادکردن زودهنگام credit/AsyncSlots پیش از مصرف callback، نتیجهٔ این بررسی نیست.

**R5-ADMISSION-DIAG = DONE_LOCAL_CAUSE_EVIDENCE / FIX_NOT_APPLIED.** GF-602/603 کامل OPEN،۱۰Gb/s دومیزبانی BACKLOG،GF-604 HOLD و Performance Gate DISABLED می‌مانند. API/wire/default/سقف‌ها/timeout/retry/writer/runtime واقعی تغییر نکرده‌اند. کامیت/پوش/PR/merge/تگ/انتشار انجام نشده است.

## دامنه و اعتبار ابزار

تمام ابزارها در `artifacts/r5-admission-diagnose-20261229/` هستند؛ پوشهٔ تازه و `go.mod` مرزی پیش از فایل‌های Go ایجاد شدند. کد واقعی محصول دست‌نخورده است. دو کپی source در Go overlay فقط دو مشاهدهٔ failure-only دارند:

1. در `requestOn`، پس از خطای همان `outputCapacityLocked(len(payload), true, async, max)` و زیر قفل‌های موجود entry/owner، ظرفیت واقعی ثبت می‌شود. هیچ نتیجه، sequence، قاب یا credit تغییر نمی‌کند؛ مسیر عادی سپس همان RequestError/NotSent را برمی‌گرداند.
2. در `candidateEndpoint.Async`، خطای برگشتی فراخوانی عمومی RequestAsync پیش از return ثبت می‌شود؛ همان meta/error برمی‌گردد. guardهای زودترِ adapter جزو این hook نیستند؛ برابری کامل با raw برای همین اجراها کنترل شد، نه فرض پوشش هر ورودی ممکن.

`instrumentation.patch` شامل همین دو درج سه‌خطی است. helperها در `gofirst_diagnostic.go` و `r5_diagnostic.go`، wrapper در `instrumentation_test.go` و mapping در `overlay.json` هستند. هیچ retry یا timestamp اضافه‌ای در حسگر وجود ندارد. هویت از header payload خوانده می‌شود؛ این به‌تنهایی CRC کامل نیست. هویت با raw و مسیر معمول مولد تطبیق داده شد. API ردشده sequence ندارد و sequence ساختگی تولید نشده است.

۱۲predicate در ترتیب source ثبت می‌شوند:

| بیت mask | شرط |
|---:|---|
| 1 / 2 | سقف قاب خروجی session / owner |
| 4 / 8 | سقف بایت صف خروجی session / owner |
| 16 / 32 | سقف ApplicationBytes session / owner |
| 64 / 128 | سقف Pending session / owner |
| 256 / 512 | سقف ResponseBytes session / owner با رزرو درخواست تازه |
| 1024 / 2048 | سقف AsyncSlots session / owner، فقط برای Async |

snapshot شامل Used/Limit/Added برای هر۱۲شرط، اندازهٔ صف خروجی، pending map، صف completed و completionRunning، هویت و حالت draining/closed است. predicateهای شمارشی با `used+1>limit` و بایتی با افزودن payload/header یا response reservation سنجیده می‌شوند. سه گروه بازگردانندهٔ خطا به ترتیب **output → pending_or_response → async** هستند. histogram هم همهٔ شرط‌های هم‌زمان را نگه می‌دارد و هم گروه اولی را که واقعاً بررسی خطا به آن می‌رسد؛ mask=1088 را صرفاً «Async-only» ننامیده‌ایم.

شمارنده و histogram برای **همهٔ رخدادها** ادامه می‌یابند؛ نمونه‌ها حداکثر۵۱۲در هر فاز برای ظرفیت و۵۱۲برای خطای API هستند. فاز۰ برای هویت ناشناخته رزرو شده و در بار واقعی صفر است. نمونه‌ها prefix هستند، نه نمونه‌گیری تصادفی؛ توزیع فراوانی فقط از histogram کامل گزارش شده است. محدودبودن snapshotها افت raw نیست.

### آزمون حسگر

`go test -race -v -overlay ... -run '^TestR5Admission' -count=1 -timeout=90s ./internal/gofirst` موفق بود:۲آزمون اصلی،۱۲زیرآزمون مسیر واقعی و۲۰رد واقعی ظرفیت، `ok .../internal/gofirst 1.022s`.

- تک‌تک۱۲predicate، اولویت گروه‌ها هنگام چند سقف هم‌زمان، ثابت‌ماندن accounting و محدودبودن نمونه‌ها همراه ادامهٔ شمارنده‌ها آزموده شد.
- wrapper، آزمون موجود `TestPhase3PendingAsyncAndResponseCapacityRollback` را بدون ویرایش آن اجرا کرد: دو نقش، دو سطح session/owner و Pending/Async/ResponseBytes.۲۰رد واقعی شامل۱۶رد Pending/Response و۴رد Async دیده شد؛ NotSent، rollback و بازیابی credit را خود آزمون موجود نیز کنترل می‌کند.
- حدود کوچکِ این آزمون، تغییر default تولیدی یا پذیرش کارایی نیست.

## نتایج کامل رد ظرفیت

جدول زیر از شمارندهٔ کامل است، نه۵۱۲نمونهٔ هر فاز. mask=1 یعنی فقط تعداد قاب خروجی session؛۱۰۲۴یعنی فقط AsyncSlots نشست؛۱۰۸۸یعنی Pending+AsyncSlots نشست؛۲۵۶یعنی فقط ResponseBytes نشست. تمام maskهای طبیعی همین چهار مقدارند؛ سایر سقف‌ها در این ردهای ابزارگذاری‌شده true نبودند.

| capture | فاز | mask=1 | mask=1088 | mask=1024 | mask=256 | کل رد |
|---|---|---:|---:|---:|---:|---:|
| diagnostic-T1-a | warmup | 0 | 18718 | 18933 | 0 | 37651 |
| diagnostic-T1-a | measurement | 0 | 81958 | 91514 | 0 | 173472 |
| diagnostic-T1-b | warmup | 75 | 28802 | 22172 | 0 | 51049 |
| diagnostic-T1-b | measurement | 109 | 132695 | 103941 | 0 | 236745 |
| diagnostic-T1-50k | warmup | 41 | 3148 | 1734 | 0 | 4923 |
| diagnostic-T1-50k | measurement | 0 | 2543 | 4436 | 0 | 6979 |
| diagnostic-T10 | warmup | 0 | 0 | 0 | 0 | 0 |
| diagnostic-T10 | measurement | 0 | 0 | 0 | 0 | 0 |
| diagnostic-P1 | warmup | 0 | 0 | 0 | 41148 | 41148 |
| diagnostic-P1 | measurement | 0 | 0 | 0 | 235389 | 235389 |
| diagnostic-M1 | warmup | 0 | 0 | 0 | 48779 | 48779 |
| diagnostic-M1 | measurement | 0 | 0 | 0 | 233612 | 233612 |

مجموع رد ابزارگذاری‌شده: warmup=۱۸۳۵۵۰ و measurement=۸۸۶۱۹۷. در هر دو نقش و هر فاز، APITotal، APIClasses، CapacityTotal، جمع maskها و جمع stageها کنترل شدند. هر دو کنترل CLI فاقد این حسگرند؛ شمار رد آن‌ها حفظ شده، ولی علت دقیق هر رد کنترل از دادهٔ فاقد snapshot ساخته نشده است. همین محدودیت دربارهٔ ردهای قدیمی نیز برقرار است.

## تفسیر source و نمونه‌های مشخص

### T: ظرفیت شامل پاسخ‌های منتظر مصرف است، نه فقط شبکه

[requestOn](../../../internal/gofirst/message_output.go:25) Pending/AsyncSlots و اعتبار پاسخ را هنگام پذیرش نگه می‌دارد. [completeLocked](../../../internal/gofirst/message_state.go:188) با رسیدن نتیجه Pending را کم می‌کند، اما برای Async، نتیجه را در صف completed قرار می‌دهد. [runCompletion](../../../internal/gofirst/message_dispatch.go:126) callback را خارج قفل اجرا می‌کند و [finishConsumer](../../../internal/gofirst/message_state.go:263) پس از برگشت callback اسلات و اعتبار باقی‌مانده را آزاد می‌کند. بنابراین `Pending<512` به معنی وجود AsyncSlots آزاد نیست.

در تمام۵۱۲۰snapshot نگه‌داری‌شدهٔ بار Async، این روابط زیر قفل برقرار بودند:

`PendingEntries = Used.Pending`

`Used.AsyncSlots = Used.Pending + CompletedLength + CompletionRunning`

مثال‌های measurement از snapshotهای واقعی، نه میانگین کل رخدادها:

- T1-a،ID=676: Pending=511،completed=1،running=0،AsyncSlots=512،out=239؛ mask=1024. صف خروجی به۲۵۶نرسیده، ولی اسلات آزاد وجود ندارد.
- T1-b،ID=1768: Pending=498،completed=13،running=1،AsyncSlots=512،out=5؛ mask=1024. این مورد اثر نگهداری اسلات تا مصرف callback را نشان می‌دهد، نه گیر دائمی callback.
- T1-b،ID=1748: Pending=AsyncSlots=512،completed=running=0،out=1؛ mask=1088. اینجا حتی بدون backlog تکمیل، درخواست‌های هنوز pending کل پنجره را گرفته‌اند؛ نسبت‌دادن همهٔ اشباع به callback غلط است.
- T1-50k،ID=22319: Pending=AsyncSlots=512 و out=0. خالی‌بودن صف writer نیز لزوماً پذیرش درخواست تازه را ممکن نمی‌کند.

در T، حداکثر پاسخ۱۰۲۴بایت و رزرو۱۰۳۴بایت است؛ در نمونه‌های اشباع Async، ResponseBytes=۵۲۹۴۰۸بایت، بسیار کمتر از۶۴MiB. سقف اعتبار پاسخ در این ردها عامل نیست. این داده، اشباع پنجرهٔ per-session تا آزادشدن نتیجه/مصرف را اثبات می‌کند؛ سهم انحصاری تأخیر شبکه، peer، reader، قفل یا worker را تعیین نمی‌کند.

### P/M: رزرو محافظه‌کارانهٔ پاسخ

adapter در P/M گزینهٔ `WithMaxResponseBytes(1024)` نمی‌دهد؛ حداکثر بدنه۱۰۴۸۵۶۶ و رزرو با header برابر۱۰۴۸۵۷۶بایت است. با بودجه۶۷۱۰۸۸۶۴بایتی، حدود۶۴رزرو کامل جا می‌گیرد. [readResponse](../../../internal/gofirst/message_reader.go:235) پس از خواندن header اعتبار اضافی را کم می‌کند؛ اعتبار actual باقی‌مانده تا مصرف حفظ می‌شود. پس ممکن است AsyncSlots زنده بیش از۶۴باشد، بدون اینکه۶۴رزرو کامل جدید جا شوند.

مثال P1،ID=72: ResponseBytes=۶۶۰۶۱۳۲۲،رزرو تازه=۱۰۴۸۵۷۶؛ جمع=۶۷۱۰۹۸۹۸، یعنی۱۰۳۴بایت بیش از سقف۶۷۱۰۸۸۶۴. Pending=63،AsyncSlots=64 و out=9؛ نه Pending=512 و نه صف خروجی پر است. mask فقط۲۵۶است. در نمونه‌های prefix، AsyncSlots مربوط به P/M تا۷۳/۷۰هم می‌رسد؛ عبارت «دقیقاً۶۴Async» ادعای صحیحی نیست.

### چندنشست

T/۱۰ در همین capture، warmup۱۰۰۰۰۰ و measurement۵۰۰۰۰۰درخواست را بدون رد/Busy/Timeout تمام کرد. در مبدأ adapter، هر نشست Client/owner جدا دارد؛ پس این کنترل فقط تغییر تعداد صف نیست و poolهای بیشتری نیز دارد. این مشاهده با گلوگاه per-session سازگار است، اما آستانهٔ ظرفیت یا مقیاس‌پذیری عمومی را اثبات نمی‌کند.

## سلامت بار؛ شکست‌ها پنهان نشده‌اند

همهٔ موارد: فقط loopback روی میزبان فعلی، GOMAXPROCS=6 برای هر فرایند، Async، payload۱۰۲۴، warmup۱s،measurement۵s،drain≤۳۵s،timeout پیش‌فرض۳۰s و spin-window=100us. همهٔ نرخ‌ها۱۰۰هزار/ثانیه‌اند، جز کنترل۵۰هزار. هر measurement۵۰۰هزار عرضه دارد، جز۵۰هزار با۲۵۰هزار. موارد متوالی و بدون تحلیل سنگین هم‌زمان اجرا شدند؛ reconciliation پس از پایان همهٔ بار بود.

| capture | mode / نشست | موفق measurement | رد مستقیم | Timeout | P99 تزریق، µs |
|---|---|---:|---:|---:|---:|
| control-before | T / 1 | 315361 | 184639 | 0 | 699.0 |
| diagnostic-T1-a | T / 1 | 326528 | 173472 | 0 | 741.7 |
| diagnostic-T1-b | T / 1 | 263164 | 236745 | 91 | >10000 |
| diagnostic-T1-50k | T / 1 | 243021 | 6979 | 0 | 180.9 |
| diagnostic-T10 | T / 10 | 500000 | 0 | 0 | 77.3 |
| diagnostic-P1 | P / 1 | 264611 | 235389 | 0 | 5254.3 |
| diagnostic-M1 | M / 1 | 266388 | 233612 | 0 | >10000 |
| control-after | T / 1 | 330866 | 169134 | 0 | 659.8 |

P99های عددی، کران‌بالای histogram۱۰۰ns هستند. در T1-b و M1 به‌ترتیب۵۸۴۳۸و۲۲۴۲۳عرضه بیش از۱۰ms lag دارند؛ بیش از۱٪ است، پس P99>10ms و رقم دقیق ادعا نشده است. P1 نیز۹۰۱عرضه پس از مرز measurement و slip=۸۳۸۴۷۶۴ns دارد. همهٔ این شکست‌ها محفوظ‌اند. فقط T10 شرط تزریق محلی را با برچسب `PASS_OBSERVED_LOCAL_RUN` گذراند؛ verdict ریشهٔ آن **INCONCLUSIVE** است، نه قبولی R5. هفت مورد دیگر `REJECT_HEALTH` و تزریق `NOT_QUALIFIED` هستند. هیچ مقایسهٔ before/after اصلاحی وجود ندارد، چون fix اعمال نشده است؛ اختلاف diagnostic/CLI علت قطعیِ overhead یا بهبود نیست.

### warmup جدا

| capture | عرضه | موفق | رد مستقیم | Timeout |
|---|---:|---:|---:|---:|
| control-before | 100000 | 78519 | 21481 | 0 |
| diagnostic-T1-a | 100000 | 62349 | 37651 | 0 |
| diagnostic-T1-b | 100000 | 48951 | 51049 | 0 |
| diagnostic-T1-50k | 50000 | 45077 | 4923 | 0 |
| diagnostic-T10 | 100000 | 100000 | 0 | 0 |
| diagnostic-P1 | 100000 | 58852 | 41148 | 0 |
| diagnostic-M1 | 100000 | 51221 | 48779 | 0 |
| control-after | 100000 | 50448 | 49552 | 0 |

مجموع measurement:۳۷۵۰۰۰۰عرضه =۲۵۰۹۹۳۹موفق +۱۲۳۹۹۷۰رد مستقیم +۹۱Timeout. مجموع warmup:۷۵۰۰۰۰عرضه =۴۹۵۴۱۷موفق +۲۵۴۵۸۳رد مستقیم. Busy، wrong، duplicate، mismatch و internal-error در هر دو فاز صفر هستند. در measurement مجموع۱۷گزارش close عمدی و۱۷گزارش با نیت نامعلوم ثبت شد؛ `unexpected_disconnects=0` این ابهام را حذف نمی‌کند.

### ReplyError دوباره دیده شد، اما جدا از رد مستقیم

در diagnostic-T1-b، هر۹۱Timeout یک Handler و یک ReplyError دارد؛ audit هویتی در `timeout-audit.json` ثبت شد. هیچ‌کدام «رد مستقیم» نیستند: این درخواست‌ها پذیرفته شده بودند. این overlay علت پذیرش را می‌بیند و نوع خطای Reply را ثبت نمی‌کند؛ بنابراین از دادهٔ تازه ErrCapacity بودن Reply، علت۶۷خطای تاریخی یا رفع مشکل پاسخ نتیجه‌گیری نشده است. بررسی قبلی [Reply](NETA_GO_R5_T1_REPLY_DIAGNOSIS_2026-12-29.md) در هشت capture خودش بازتولید نداشت؛ این مشاهدهٔ تازه آن سابقه را بازنویسی نمی‌کند، ولی وضعیت جاری مسئلهٔ Reply اکنون **FAILURE_REPRODUCED / CAUSE_INCONCLUSIVE** است.

## حدود اطمینان و کار انجام‌نشده

- علت ظرفیت در همین captureهای ابزارگذاری‌شده مستقیم مشاهده شده است. شمارندهٔ کامل، نرخ واقعی نسخهٔ عادی را نمایندگی قطعی نمی‌کند؛ hook شکست زیر قفل و ثبت API می‌تواند زمان‌بندی را عوض کند. دادهٔ دو کنترل بدون overlay و تمام شکست‌ها جدا حفظ شدند.
- هر۵۱۲۰نمونهٔ جفت‌شده `RequestError(NotSent)` با کلاس capacity، یک Offer و یک AdmissionReject در A و هیچ رخداد B/Completion دارند. شمار کل API/ظرفیت/raw در هر فاز نیز برابر است؛ ادعای join جداگانهٔ هویت هر یک از یک‌میلیون رخداد نشده است.
- این ردها پیش از ساخت قاب/sequence‌اند؛ آن‌ها را Busy مقصد، timeout درخواست پذیرفته‌شده یا مفقودی قطعی شبکه نمی‌نامیم.
- هیچ دلیل کافی برای «صرفاً writer گیر کرده» یا «صرفاً callback کند است» نداریم. اشباع Pending با completed=0 نیز دیده شده است. نمونه‌ها prefix محدودند و فرکانس نمونه‌ها به کل رخدادها تعمیم داده نشده است.
- آزادسازی AsyncSlots و buffer credit قبل از پایان مصرف، نقض عمر منابع است؛ افزایش حدها ممکن است فقط محل فشار را جابه‌جا کند. این تشخیص مجوز چنین تغییرهایی نیست.
- full matrix۷۵اجرا، دوام۷۲۰میلیونی، پذیرش one-way/SLA، محیط دومیزبانی۱۰Gb/s و baseline تأییدشده همچنان نداریم. اطلاعات ساعت/تأخیر را با RTT/2 یا PTP ساختگی جایگزین نکردیم.

## نسخه، هش و بازتولید

۲۵۴ورودی Go/Python/build با snapshot پیش از این ادامه برابرند؛ اثرانگشت snapshot تأییدشده:

`9533ea67f7603953dfea97d26b4219a500b52719dfad3decba1e6ab07efe9361`

۱۶فرایند exit=0؛۱۸۰۱۶۳۷۵رخداد attempted=recorded؛ افت و write error صفر.۶۴فایل manifest/events/ready/resources و۱۲sidecar، همراه ابزارها/logها در ledger بررسی شدند؛ مجموع events/ready/resources=۱۱۵۳۶۶۳۱۳۵بایت. ledger۱۴۰فایل را ثبت می‌کند. make ci/race کامل محصول دوباره اجرا نشد؛ source محصول تغییر نکرده و آزمون تازه، حسگر موقت را سنجیده است.

| شاهد | SHA-256 |
|---|---|
| CLI کنترل،۶۷۴۲۵۴۴بایت | `a673adac9819bc82a861cf1e5a945a815f14b29dee4901c6a2b80e61b1e25e45` |
| diagnostic.test،۸۰۳۶۹۶۹بایت | `1cc60d4362ffd7a0eb4afc71fc7e5da27ac585582ff67b00895e5293113b7784` |
| overlay.json | `18b126a227d76b16406400149a85848ba3ec74c603101acea69aff266062dc04` |
| instrumentation.patch | `a53d63938303f58bac10e3162c970f3b8e5e62ac295b06f312fe5602b0bf8e9f` |
| overlay-tests.log | `3e05c1948eba3955de13bd63d7d58f1679fa4e602e55b392ec9414d086751feb` |
| result.json | `f8284923c939abf3f031c2242b02461c212fea78e2e99bef6335dd1e9fae2dc5` |
| analysis.json | `d782484d87a5a98c5444887aace491256cfd8a1025d3cd175325ce6d148bff05` |
| sample-summary.json | `3669bf4d1f09e4be25d8fbd108ff67254ddbbe47b288c43563f3745bcadf9454` |
| timeout-audit.json | `f56fe3578ee95fb8f104ae469aa714e1d4ff9672ff372d68513e89d522f4506e` |
| verification.json | `d370a4abc3736e314c1fe2a75f25b67cc06ab25cfaaf3999134d5563242e73e9` |

پیش‌پرواز:۲۴۰۲۵۷۱۷۱۴۵۶بایت داده و۱۳۱۶۵۴۱۸۰۸۶۴بایت scratch آزاد؛ بودجهٔ این بار محدود۱٫۶GB raw به‌اضافهٔ۱۰GiB ذخیره بود. این، ظرفیت ماتریس/دوام کامل نیست. میزبان مشترک Linux و Go1.27.4؛ هیچ affinity/governor/OS یا برنامهٔ دیگران تغییر/متوقف نشد. raw با CLOCK_MONOTONIC مشترک، boot ID و time namespace برابر و `--same-host-monotonic` تطبیق داده شد؛ sidecar هیچ زمان اضافه‌ای ندارد. تاریخ روز محلی۲۹دسامبر با UTC روز۲۸دسامبر captureها مخلوط نشده است.

محیط ساخت: `PATH=/usr/local/go/bin:$PATH GOCACHE=/tmp/neta-go-gocache GOWORK=off GOPROXY=off GOTOOLCHAIN=local`؛ فرمان‌های زیر سابقهٔ اجرا از ریشهٔ مخزن‌اند و همان متغیرها را دارند:

```bash
GOMAXPROCS=2 go test -race -v -overlay artifacts/r5-admission-diagnose-20261229/overlay.json -run '^TestR5Admission' -count=1 -timeout=90s ./internal/gofirst
```

```bash
GOMAXPROCS=6 go build -trimpath -o artifacts/r5-admission-diagnose-20261229/r5-control ./cmd/r5
```

```bash
GOMAXPROCS=6 go test -c -overlay artifacts/r5-admission-diagnose-20261229/overlay.json -o artifacts/r5-admission-diagnose-20261229/r5-diagnostic.test ./cmd/r5
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-admission-diagnose-20261229/capture.py
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-admission-diagnose-20261229/analyze.py
```

```bash
python3 -I -B artifacts/r5-admission-diagnose-20261229/sample_summary.py
```

```bash
python3 -I -B artifacts/r5-admission-diagnose-20261229/timeout_audit.py
```

```bash
python3 -I -B artifacts/r5-admission-diagnose-20261229/verify.py
```

native wrapper با `-test.run=^TestAdmissionDiagnosticRun$ -test.count=1 -test.timeout=90s` و `NETA_R5_DIAGNOSTIC_ARGS` شامل JSON آرگومان‌های CLI اجرا شد؛ `NETA_R5_ADMISSION_DIAG_OUT` sidecar تازه با O_EXCL است. مشترک CLI: `--scope=single-host --implementation=candidate --mode=<T/P/M> --sessions=<1/10> --rate=<100000/50000> --duration=5s --warmup=1s --drain=35s --spin-window=100us`. سرور `--role=server --address=127.0.0.1:0` و client پورت اعلان‌شده دارد. فرمان دقیق، env پیکربندی، run-id، timestamp و manifest هر جفت در result.json/driver محفوظ‌اند؛ driver فقط child خودش را terminate و join می‌کند.

analyze برای هر جفت، `scripts/qualification/r5_reconcile.py --a <A> --b <B> --output <fresh.json> --same-host-monotonic` را اجرا کرد؛ هر هشت exit=0 و `raw_acquisition.verified=true` دارند. rawها `artifacts/r5-admission-diag-{label}-20261229-{A,B}` هستند. آرگومان‌های clock/domain و hashها بررسی شدند؛ verdict سلامت مستقل از صحت acquisition است.

برای تکرار، پوشه/output/run-id تازه و preflight تازه لازم است؛ فرمان‌های تاریخی را برای بازنویسی شواهد موجود استفاده نکنید. artifacts، Go overlay، binary و raw **ignored و محلی** هستند، نه منتقل‌شده با Git. روی میزبان فاقد آن بسته، حسگر باید طبق مشخصات فوق دوباره ساخته/اعتبارسنجی و هش نسخهٔ تازه ثبت شود؛ وجود فایل‌های محلی فرض نشود.

## ادامه

تشخیص مستقیم پذیرش تمام است؛ بهینه‌سازی هنوز انجام نشده است. اگر ادامهٔ بررسی مسیر تک‌نشست انتخاب شود، اندازه‌گیری زمان تخلیهٔ pending، دریافت پاسخ، انتظار قفل و شروع/پایان completion با حفظ قرارداد عمر منابع، مبنای تصمیم بعد است؛ این گزارش به‌تنهایی یک تغییر مشخص runtime را تأیید نمی‌کند. مسئلهٔ Reply با وجود بازتولید تازهٔ۹۱مورد هنوز فاقد نوع خطای ثبت‌شده است و باز می‌ماند.
