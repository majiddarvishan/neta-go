# R5 — اصلاح محدود writer، 2026-12-29

**وضعیت زیرکار:** `DONE_LOCAL_WRITER_FIX_EVIDENCE / REMAINING_R5_FAILURES / NOT_QUALIFIED`

**خلاصهٔ نتیجه:** اصلاح خصوصی انجام شد و گیت‌های کامل محلی گذشتند. در دوCLI متوازنِ صد‌هزار/ثانیه، موفق‌هایmeasurement از991690به998768ازیک‌میلیون، ردها از7949به1019 وTimeout از361به175 رسید؛اما پس هنوز38Busy و175Timeout دارد. CPU مسیرwriter اندکی کمتر شد، نه همهٔ هزینه‌ها/همهٔ نمونه‌ها. هر8main شرط تزریق مولد را رد کردند؛هیچ پذیرشR5 یا رفع کامل خطا ادعا نمی‌شود.  
**مجوز:** دستور «اصلاح writer»، [DECISION_LOG §122](../../DECISION_LOG.md)، پس از [تشخیص §121](NETA_GO_R5_WRITER_DIAGNOSIS_2026-12-29.md). هیچ مجوز کامیت/پوش/انتشار، افزایش سقف یا پذیرش R5 صادر نشده است.

## 1. اصلاح انجام‌شده و مرز آن

این اصلاح هزینهٔ قفل‌گیری و اعلان تکراری writer را کم می‌کند؛ **انتخاب و نوشتن همچنان تک‌قابی است**. batching انجام نشد، زیرا D-014 کنترل آماده را در نخستین انتخاب بعدی مقدم می‌داند و D-016 باید امکان حذف قطعی قابِ هنوز در صف را نگه دارد. پیش‌برداشت گروهی قاب‌ها برای کم کردن syscall با این معیارهای سخت یکسان نیست.

تغییر در [message_output.go](../../../internal/gofirst/message_output.go:310):

- زیر همان entry→owner locks انتخاب، عملیات `internalActive` ثبت می‌شود. در همین نقطه، closed/internalCause/stopped بررسی شده، مسئولیت یک قاب گرفته و مهلت مطلق همان قاب تعیین می‌شود.
- اجرای checkpoint/SetWriteDeadline/writeBind/clear-deadline بیرون همهٔ runtime lockها می‌ماند.
- storage و ApplicationBytes پس از IO طبق قرارداد آزاد و سپس عملیات داخلی بازنشسته می‌شود. admission credit منبعِ بسته‌شده تا پایان استفاده و گزارش‌های باقی‌مانده حفظ می‌شود.
- قفل‌های حسابداری پس‌نوشتن فقط تا انتخاب بعدی حمل می‌شوند؛ هیچ انتظار کانال یا کار شبکه زیر آنها نیست. مسیر idle هر دو را پیش از انتظار آزاد می‌کند. مسیرهای error/closeAfter/closed/stopped نیز پیش از finish/return قفل‌ها را آزاد می‌کنند.

در [message_internal.go](../../../internal/gofirst/message_internal.go:143)، `internalIOWork` فقط capture کار frame-local و containment بیرون قفل‌ها را مشترک می‌کند. دو caller آن writer دارای عملیات ثبت‌شده و `internalIO` معمول‌اند. reader/Bind همچنان validation و deferred retirement قبلی internalIO را دارند. هیچ recovery روی تغییر نیمه‌کارهٔ صف یا حسابداری اضافه نشد؛ D-041 محدود نشده است.

در مسیر دارای backlog، هفت اخذ مستقیم entry/owner در مسیر قبلیِ انتخاب/guard/retirement/postwrite به دو اخذِ postwrite که برای انتخاب بعدی نیز استفاده می‌شوند کاهش یافته است. این **شمارش ساختار کد** برای مسیر مداوم است، نه شمارش پویا/تمام mutexهای runtime؛ lockهای Stats/handle، signal و سایر goroutineها از آن حذف نشده‌اند. مسیر idle نیز جداگانه تست شد.

FIFO، اولویت control و BusyBurst، یک قاب جاری، لغو queued با NotSent، Unknown برای قاب شروع‌شده، ادامهٔ قاب هنگام لغو صرفِ Request، deadline مطلق مستقل از RequestTimeout، بسته‌شدن اتصال پس از هر Write Error، lifetime داده‌ها، API/wire/default/سقف‌ها/retry و layout اشیای runtime ثابت‌اند. بافر، صف یا بودجهٔ جدیدی اضافه نشد. syscallهای هر قاب عمداً تجمیع نشده‌اند؛ رفع کامل فشار یا همهٔ ReplyErrorها ادعا نمی‌شود.

## 2. هویت ورودی و حفظ کار قبلی

HEAD=`b0562cf242ba97250d2d3bb00f26ae875574cda0` روی `docs/go-first-design-20261223` همراه تمام تغییرات کامیت‌نشدهٔ قبلی است. HEAD به‌تنهایی source نهایی آزموده‌شده نیست.

- مبنای قبل:269ورودی، اثر `8b4b98dcdaecbf2aa8019a14883ab4947bcc2978a105cb3afa227f0bb72da9aa`؛ CLI قبل=`afac351063cee7eba8767714b5deacf5bd0896703cc3d2695ee48d7e50b1c255`.
- نهایی:270ورودی، اثر `91f38e0fc3f6d3fc7f374abf3b5b8c54846b17ccf770cd4565b4152ad53b7576`؛ تنها دو فایل قبلی message_output.go/message_internal.go تغییر کرده و267ورودی دیگر برابرند. [message_writer_test.go](../../../internal/gofirst/message_writer_test.go) تازه است.
- [ورودی‌های قبل](../../../artifacts/r5-writer-fix-20261229/inputs-before.json)، [snapshot نهایی](../../../artifacts/r5-writer-fix-20261229/inputs-final.json)، [گیت نهایی](../../../artifacts/r5-writer-fix-20261229/correctness-final.json) و [buildها](../../../artifacts/r5-writer-fix-20261229/builds-final.json) محفوظ‌اند.

reader/handoff قبلی، internal/core، wire، facade و گزارش‌های قبلی دست‌نخورده‌اند. دو فایل source قبل، CLI قبل و تمام captureهای شکست/موفقیت حفظ شده‌اند. هیچ تگ، شاخه یا دادهٔ دیگران پاک نشده است.

## 3. شواهد صحت

محیط: Go1.27.4، GOMAXPROCS=2، `GOWORK=off GOPROXY=off GOTOOLCHAIN=local`، `GOCACHE=/tmp/neta-go-gocache`. همهٔ شش گیت نهایی exit0 شدند.

| گیت تازه | نتیجه |
|---|---|
| دو regression تازهٔ writer، race×20 | 40پاس اصلی/40برگ، بدون fail/skip |
| unit کامل uncached | 476اصلی/1450برگ و2Example؛6skip صریح |
| Go-first در unit کامل | 173اصلی/893برگ؛بدون fail/skip |
| root+gofirst+wire،race/shuffle×20 | 3980اصلی/18960برگ و1Example؛بدون fail/skip |
| make ci | `Pre-merge gate (make ci): PASS`؛golden پین‌شدهٔ C++ وGo codec نیزPASS |
| qualification Python | 66آزمون OK |
| internal/r5+cmd/r5 باrace | 45اصلی/64برگ؛1skip diagnostic |
| examples/cluster باrace | 2آزمون e2e PASS |

skipهای unit: `TestMemoryStabilitySoak`، `TestReconnectSoak`، `TestTargetWorkload`، `TestNetaCPPServerWithGoClient`، `TestGoServerWithNetaCPPClient` و `TestPacingDiagnostic`. بسته‌های فاقد فایل آزمون، تست skipشده شمرده نشده‌اند. اجرای soak/بار هدف/دوinterop زنده یا campaign سنگین از این پاس‌ها نتیجه نمی‌شود. warningهای کامپایل C++ در log گیت محفوظ‌اند.

آزمون‌های تازه، لغو قطعی قاب بعدی در صف حین نوشتن قاب جاری، عدم ارسال آن پس از آزادشدن writer، ترتیب پیام بعدی، 20چرخهٔ idle/resume و checkpoint بیرون هر دو قفل همراه با credit زنده را پوشش می‌دهند. تست‌های موجود priority/BusyBurst/Unbind، zero/partial-write، deadline از انتخاب و عدم تمدید با پیشرفت، لغو Sync/Async هنگام نوشتن، یک‌بار settlement و internal fault/containment نیز در گیت‌های کامل اجرا شدند.

**شکست نخست محفوظ است:** آزمون تازهٔ idle/resume در اولین focused run در `client.Stop` به deadline رسید، زیرا peerِ net.Pipe به Unbind عادی پاسخ نمی‌داد. writer تمام20پیام را پیش از آن درست نوشته بود. peer در teardown صریحاً بسته و active-zero منتظر شد؛ assertions رفتار writer ضعیف نشد و هیچ تست قبلی برای عبور این شکست تغییر نکرد. سپس هر دو تست20بار باrace و گیت‌های کامل موفق شدند. log نخست [focused-race.jsonl](../../../artifacts/r5-writer-fix-20261229/focused-race.jsonl) پاک یا پاس نامیده نشده است.

[بازبینی مستقل محدود](../../../artifacts/r5-writer-fix-20261229/review.md) دو فایل اصلاح را با نسخه‌های قبل و مسیرهای close/report-source مقایسه کرد و نقص تأییدشده نیافت؛ این review فقط خواندنی و بدون build/test/load بود، نه اثبات کل runtime. Tier2 graph و source مربوط تطبیق یافتند؛ artifacts عمداً excludedاند و sourceشان مستقیم خوانده شد.

## 4. سنجش کوتاه محلی

8main متوالی روی loopback، modeT، یک نشست، Async، payload1024، warmup1s، measurement5s، drain≤35s، RequestTimeout30s و spin100µs؛ GOMAXPROCS=6 برای هر فرایند. ترتیب چهار CLI اصلی before/after/after/before متوازن است، سپس before/after50k وCPU قبل/بعد. CPU wrapper فقط native Go test entry است و هیچ timestamp یا حسگر در مسیر پیام اضافه نمی‌کند؛ before wrapper فقط دو source اصلاح‌شده را به نسخهٔ قبل overlay می‌کند. CLIهای main واقعاً باینری معمول قبل و بعدند.

smoke مجزای TCP با race، نرخ1000، warmup100ms وmeasurement200ms نیز اجرا شد. تحلیل سنگین/reconciliation/pprof پس از توقف تمام بار بود. میزبان shared است؛ تخصیص هسته/OS/governor تغییر نکرد. این پروتکل کوتاه، full R5،ماتریس75اجرا،دوام720m-request،دو میزبان10Gb/s یا SLA یک‌طرفه نیست.

raw بر Linux CLOCK_MONOTONIC مشترک با boot ID و time namespace برابر تطبیق داده می‌شود. raw WallNS در این scope UTC نیست. timestamp فرایندی Go اضافه نشده؛ PTP/clock.csv جعلی یاRTT/2 به کار نرفته است.

### 4.1. تمام measurementها

هرسطر5ثانیه و500000عرضه است، جز دو50k با250000عرضه. P99 از مرتب‌سازی کامل raw است، نه histogram بریده:

| capture | موفق | رد مستقیم | Busy | Timeout | P99 lag (ns) |
|---|---:|---:|---:|---:|---:|
| before-a | 497498 | 2388 | 0 | 114 | 385798 |
| after-a | 498784 | 1003 | 38 | 175 | 270099 |
| after-b | 499984 | 16 | 0 | 0 | 241054 |
| before-b | 494192 | 5561 | 0 | 247 | 469489 |
| before-50k | 250000 | 0 | 0 | 0 | 243548 |
| after-50k | 250000 | 0 | 0 | 0 | 183309 |
| before-cpu | 497991 | 2009 | 0 | 0 | 353886 |
| after-cpu | 497850 | 2133 | 0 | 17 | 338699 |

جمع measurement: **3500000 = 3486299موفق + 13110رد + 38Busy + 553Timeout**. چهارCLI اصلی قبل/پس هرکدامیک‌میلیون عرضه دارند: قبل991690موفق/7949رد/361Timeout؛پس998768موفق/1019رد/38Busy/175Timeout. بهبود همین cohort محلی مشاهده شد، نه اثر آماری مستقل از نویز یا تضمین ظرفیت پایدار. after-a نسبت بهbefore-a Timeout بیشتری دارد؛ درCPU نیزbefore صفر وafter17Timeout است و نباید حذف شود.

هر8main مولد=`NOT_QUALIFIED`؛کمترینP99=183309ns بزرگ‌تر ازحد100000ns است. همهٔ ثانیه‌هایmeasurement درمحدودهٔ1% نرخ بودند،ولی این P99 را جبران نمی‌کند. late offerها:after-b شش مورد/slip58260ns،after-50k سه مورد/71885ns،before-cpu یک مورد/3348ns وafter-cpu دو مورد/27518ns؛سایرها صفر. ششroot صد‌هزار=`REJECT_HEALTH`؛دو50k فقطmeasurement سالم وroot=`INCONCLUSIVE`اند. before-50k درwarmup رد دارد. معیارهای محافظه‌کارانهٔ environment/open_loop/120k درreconciler false باقی‌اند؛اجرای کوتاه،تأیید lab یاformal generator نیست.

### 4.2. warmup جداگانه

| capture | موفق | رد مستقیم | Busy | Timeout |
|---|---:|---:|---:|---:|
| before-a | 98278 | 1722 | 0 | 0 |
| after-a | 94358 | 5642 | 0 | 0 |
| after-b | 100000 | 0 | 0 | 0 |
| before-b | 93230 | 6770 | 0 | 0 |
| before-50k | 47029 | 2971 | 0 | 0 |
| after-50k | 50000 | 0 | 0 | 0 |
| before-cpu | 76062 | 23938 | 0 | 0 |
| after-cpu | 86725 | 13275 | 0 | 0 |

جمع warmup: **700000 = 645682موفق + 54318رد**؛Busy/Timeout صفر. cold-start/jitter وP99 بزرگ warmup در raw محفوظ است؛رد warmup بهmeasurement منتقل یا ازگزارش حذف نشده است.

### 4.3. تمام موفق‌های raw؛ نه فقط نمونهٔ سریع

واحدmeanهاµs است. ستونآخرP99 کل Offer→Completion موفق‌هاست. این cohort شرطی موفق‌هاست؛شکست‌ها درجدول قبلی جدا وکامل‌اند. intervalها خالص شبکه یاone-way SLA نیستند.

| capture | Offer→Handler | Handler→Reply-return | Reply-return→Completion | Offer→Completion | P99 Offer→Completion |
|---|---:|---:|---:|---:|---:|
| before-a | 432.808 | 2.275 | 203.509 | 638.591 | 3363.059 |
| after-a | 154.076 | 2.133 | 229.615 | 385.823 | 3086.397 |
| after-b | 143.278 | 2.134 | 179.750 | 325.162 | 1552.761 |
| before-b | 311.777 | 2.295 | 285.417 | 599.489 | 3788.271 |
| before-50k | 187.252 | 2.823 | 126.059 | 316.135 | 3259.178 |
| after-50k | 100.742 | 2.721 | 113.217 | 216.679 | 1709.649 |
| before-cpu | 504.282 | 2.210 | 184.367 | 690.860 | 3234.584 |
| after-cpu | 260.386 | 2.200 | 422.332 | 684.918 | 5143.118 |

بعد ازاصلاح همهٔ اجزا بهتر نشده‌اند:Reply-return→Completion درafter-a وafter-cpu بدتر است،وCPU-after دارایP99 بزرگ‌تر است. چهار overlap منفیِ Reply-return→Completion،یک مورد درهرکدامbefore-b/before-50k/after-50k/after-cpu،بدونclamp محفوظ‌اند؛log برگشت Reply می‌تواند پس ازرسیدن پاسخ به مبدأ ثبت شود. جمع intervalهای همان ID دقیقاً باکل برابر شد. [تحلیل raw](../../../artifacts/r5-writer-fix-20261229/analysis.json).

### 4.4. audit هویتی شکست‌ها

تمام553Timeout measurement دقیقاً یک Handler ویکReplyError همان ID/session/phase/direction دارند:114before-a،175after-a،247before-b و17after-cpu. تمام38Busy درafter-a بدونHandler/ReplyError هستند؛کلاس جدا. warmup هیچTimeout ندارد. نوع خطا وsnapshot جدید دراین مطالعهٔ بدونحسگر ثبت نشده‌اند؛از820رخداد نوع‌دار §121 نمی‌توان برایاین553مورد نوع قطعی ساخت. [تمام تطبیق‌ها](../../../artifacts/r5-writer-fix-20261229/failure-audit.json).

wrong/duplicate/identity-mismatch/internal-error/unclassified/unoffered/without-result صفرند. هشتclose عمدی وهشتclose دارایambiguity درmeasurement حفظ شده‌اند؛unexpected=0 به معنی حذفambiguity نیست. Stop وWaitCallbacks تمام18فرایند بدونخطا پایان یافتند. smoke race هر300درخواست را موفق کرد،نهqualification.

## 5. CPU قبل/بعد؛ بهبود محدود، نه افت همهٔ contentionها

[پروفایل‌ها و فرمان‌ها](../../../artifacts/r5-writer-fix-20261229/result.json) و خروجی‌های بدونpruning [before-A](../../../artifacts/r5-writer-fix-20261229/before-cpu-A.all-unfiltered-cum.txt)،[before-B](../../../artifacts/r5-writer-fix-20261229/before-cpu-B.all-unfiltered-cum.txt)،[after-A](../../../artifacts/r5-writer-fix-20261229/after-cpu-A.all-unfiltered-cum.txt)،[after-B](../../../artifacts/r5-writer-fix-20261229/after-cpu-B.all-unfiltered-cum.txt) محفوظ‌اند.

اعداد ثانیهٔ CPU تجمعی‌اند؛stackهایnested قابل جمع نیستند. `syscall.write` وMutex.Lock جدول برای **تمام فرایند** هستند،نه attribution دقیق بهwriter؛generator/recorder/file IO نیز درفرایند وجود دارند. ازنسبت کلsyscall.write بهwriteMessages،سهم خالص writer یاkernel-blocking استخراج نمی‌شود.

| مؤلفه | قبل A | پس A | قبل B | پس B |
|---|---:|---:|---:|---:|
| کل CPU samples | 15.24 | 15.34 | 11.27 | 11.06 |
| writeMessages | 5.09 | 4.87 | 4.75 | 4.60 |
| writeBind | 4.12 | 3.88 | 3.92 | 3.93 |
| syscall.write،تمام فرایند | 4.10 | 3.83 | 3.95 | 3.88 |
| readMessages | 2.60 | 2.55 | 2.30 | 2.38 |
| Mutex.Lock،تمام فرایند | 1.54 | 2.17 | 0.72 | 0.65 |

درهمین دوCPU capture،پذیرش دو فاز مبدأ از574053به584592 رسید،پس حجم کار یکسان نیست. CPU writer مبدأ5.09→4.87s ومقصد4.75→4.60s اندکی کمتر شد،اماCPU کل مبدأ افزایش یافت وMutex.Lock کل مبدأ1.54→2.17s است؛کاهش همهٔ contentionها ادعا نشده. wallقبل7.31/8.25s وپس36.25/36.57s به دلیلdrain17Timeout متفاوت است؛CPU ازwall کم نشده واینها تکرار آماری متعدد نیستند. هزینهٔ نوشتن تک‌قابی پابرجاست واین اصلاح syscallها را batch نمی‌کند.

## 6. ledger و بازتولید

[verification.json](../../../artifacts/r5-writer-fix-20261229/verification.json) شامل170فایل باdigestنهایی است؛18فرایندexit0=16main+2smoke،**20799158رخداد** attempted=recorded،صفرdrop/write-error و1332188669بایتevents/ready/resources. تمام270ورودی نهایی برابر snapshot،267ورودی قبلی دیگر و5گزارش قبلی برابرند؛237فایل ledgerتشخیص قبلی دوباره تأیید شد. بررسی نهایی متن گزارش جدا ازledger خام است تاچرخهٔhash ایجاد نشود.

| شناسه | SHA-256 |
|---|---|
| CLI قبل | `afac351063cee7eba8767714b5deacf5bd0896703cc3d2695ee48d7e50b1c255` |
| CLI پس | `23d99eed0a5b0a3ed8d3b756779fe90b3374388b5271b399b6a7ca72f4c03644` |
| ledger نهایی | `5a2f5f6b5a8e4c075b07cc73cdfeb857a7067601929eadbb9c7ce4a8a771c51a` |
| اثر ورودی نهایی | `91f38e0fc3f6d3fc7f374abf3b5b8c54846b17ccf770cd4565b4152ad53b7576` |

recipeها: [validate.py](../../../artifacts/r5-writer-fix-20261229/validate.py)،[build.py](../../../artifacts/r5-writer-fix-20261229/build.py)،[capture.py](../../../artifacts/r5-writer-fix-20261229/capture.py)،[analyze.py](../../../artifacts/r5-writer-fix-20261229/analyze.py)،[failure_audit.py](../../../artifacts/r5-writer-fix-20261229/failure_audit.py) و[verify.py](../../../artifacts/r5-writer-fix-20261229/verify.py). فرمان‌های هرrole دقیقاً درresult.json وگیت‌ها درcorrectness-final.json ثبت‌اند. این helperها ازخروجی تازه محافظت می‌کنند؛برایاجرای مجدد workspace/run-id/output تازه بسازید،نه حذف یاoverwrite شواهد حاضر. overlayها مسیر مطلق محلی دارند ودرمقصد باید ازsourceهمسان بازتولید/بررسی شوند.

فرمان گیت تکرارپذیر باهمان محیط آفلاین ذکرشده،ازریشه:

```bash
go test -json -race -shuffle=on -count=20 -timeout=300s . ./internal/gofirst ./internal/wire
```

```bash
make ci
```

```bash
go test -json -race -count=20 -timeout=180s -run '^TestMessageWriter' ./internal/gofirst
```

```bash
go tool pprof -top -cum -nodecount=0 -nodefraction=0 -edgefraction=0 artifacts/r5-writer-fix-20261229/r5-after-final.test artifacts/r5-writer-fix-20261229/after-cpu-B.cpu
```

کلraw/helper/overlay/binary/profileها ignored ومحلی‌اند؛Git آنها را منتقل نمی‌کند. برایبازپخش عددی،انتقال امن بسته وsource دقیق لازم است؛checkout تنها کافی نیست. هیچ artifact به زورstage نشد و هیچ commit/push/PR/merge/tag/release انجام نشد.

## 7. وضعیت ادامه

زیرکار محدود اصلاح writer باصحت کامل محلی و شواهد قبل/بعد بسته است؛parent Reply وR5کامل بسته نیستند. کاهش overhead با انتخاب تک‌قابی انجام شد،نه اصلاح قرارداد یا افزایش سقف. بهبود محلی مشاهده شد،اماafter-a دارای38Busy/175Timeout وafter-cpu دارای17Timeout است؛تمام مولدهایmain نامعتبرند وtype جدید نیز ثبت نشده است. هیچادعایwhole-runtime readiness،ظرفیت نهایی،SLAیک‌طرفه،ماتریس75اجرا یا دوام720m-request نداریم.

GF-602/603کامل `OPEN`،10Gb/s در `BACKLOG`،GF-604 در `HOLD` وPerformance Gate `DISABLED` می‌مانند. ادامهٔبهینه‌سازی یا تغییر قرارداد،مجوز این زیرکار را به‌عنوان اختیار باز ونامحدود ندارد.

