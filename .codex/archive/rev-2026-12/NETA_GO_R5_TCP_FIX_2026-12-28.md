# R5 — اصلاح timer و readiness در Go-first، ۲۰۲۶-۱۲-۲۸

## دامنه و مبنا

مجوز: `.codex/DECISION_LOG.md` §114، دستور صاحب پروژه «شروع اصلاح» در پاسخ به پیشنهاد اصلاح timer و اعلان مشترک. تشخیص پیشین §113 و تمام شکست‌های قبل محفوظ‌اند؛ این مجوز به معنی پذیرش R5 یا مجوز کامیت/پوش نیست.

- HEAD: `0396539e3fb8da47c8b18e4d1c28633b1fd6d307` روی `docs/go-first-design-20261223`، به‌علاوهٔ working tree؛ SHA نهایی PR نیست.
- ۲۵۴ ورودی ساخت/آزمون ثابت، اثرانگشت SHA-256 روی JSON مرتب با separators=(',', ':'): `9533ea67f7603953dfea97d26b4219a500b52719dfad3decba1e6ab07efe9361`.
- capture قبل: `artifacts/r5-runtime-wake-fix-20261228/inputs-before.json`،۲۵۹ ورودی با دامنهٔ وسیع‌تر shell. فقط۸فایل تولیدی موجود و۶فایل آزمون در `internal/gofirst` تغییر کردند؛ یک فایل تولیدی و دو فایل آزمون اضافه شدند.۲۴۵ورودی موجود دیگر، از جمله CLI/ابزار R5، API، تنظیمات، codec و موتور مرجع، بایت‌به‌بایت ثابت‌اند. ledger: `artifacts/r5-runtime-wake-fix-20261228-v2/scope-audit.json`.
- Go از `/usr/local/go/bin`، `GOCACHE=/tmp/neta-go-gocache`، `GOWORK=off GOPROXY=off GOTOOLCHAIN=local`. آزمون‌ها با `GOMAXPROCS=2`؛ سنجش TCP با۶برای هر یک از دو فرایند روی همین میزبان مشترک، نه میزبان اختصاصی.
- باینری نهایی CLI،۶۷۴۲۵۴۴بایت: `5af123be748bd6f7eccc2787969a618683374a5b9e56299da98fc97784a36005`.

## تغییر داخلی

۱. **deadline heap شاخص‌دار برای هر نشست.** map توالی برای lookup پاسخ باقی است. پذیرش درخواست، یک عضویت heap می‌سازد و مسیر مشترک settlement آن را پیش از حذف map خارج می‌کند. حذف، خانهٔ backing array را nil و index را ‎-1 می‌کند؛ درخواست نهایی‌شده در heap باقی نمی‌ماند. ظرفیت تابع بیشینهٔ pending پذیرفته‌شده است، نه تعداد تاریخی درخواست‌ها. `message_deadlines.go` و اتصال آن در `message_output.go`/`message_state.go`.

۲. **timer بدون scan کامل map در هر اعلان.** timer فقط ریشه‌های واقعاً منقضی را نهایی می‌کند. زمان بعدی از ریشهٔ heap، probe و idle به‌دست می‌آید؛ deadline زودتر، timer همان نشست را بیدار می‌کند. حذف یا عقب‌رفتن earliest می‌تواند یک wake زودهنگام و بی‌ضرر باقی بگذارد، نه timeout دیررس. Stop/drain، Enquire و Unbind همچنان مهلت دارند. پیمایش طبیعی pending هنگام بستن نشست برای settlement همهٔ درخواست‌ها حذف نشده است.

۳. **readiness خصوصی و coalesced.** writer/timer هر نشست کانال cap=1 خود را دارند؛ پیام یک نشست writer/timer نشست‌های دیگر را بیدار نمی‌کند. Application، Completion و Lifecycle کانال‌های مجزای مالک دارند. پس از برداشت از صف، اگر کار آماده باقی باشد worker اعلان را relay می‌کند؛ صرفاً یک token بدون relay می‌توانست چند worker موجود را به یک worker فعال تقلیل دهد. رشد، سقف، بازنشستگی، Goexit و صف‌بندی هر نشست تغییر سیاست ندارند.

۴. **observer عمومی از readiness جداست.** `changeLocked` زیر mutex همان generation جاری را به مشاهده‌گر می‌دهد؛ `signalLocked` فقط generation مشترکِ واقعاً subscribed را می‌بندد و بعد nil می‌کند. بدون subscriber، تخصیص/close کانال در هر پیام وجود ندارد. تمام waitهای Stop/quiescence و helperهای آزمون از subscription زیر قفل استفاده می‌کنند.

۵. **توقف قطعی جدا از graceful Context.** لغو Context مالک در شروع graceful Stop، کانال `workerStop` را نمی‌بندد. آن کانال فقط با `r.stopped` بسته می‌شود تا همهٔ workerهای idle خارج شوند. صف موجود پیش از بررسی stopped پردازش می‌شود؛ callback/report دیررس پس از Stop همچنان worker لازم را می‌سازد. بسته‌شدن نشست، writer/timer خودش را حتی پیش از بازگشت `Conn.Close` معطل بیدار می‌کند، ولی debt مربوط به Close و انتظار شبکه زود آزاد نمی‌شود.

API، wire، defaultها، سقف‌های pending/queue/credit/worker، semantics Busy، رزرو پاسخ تا پایان واقعی مصرف/خواندن، نسل اتصال و D-041 تغییر نکردند. scratch/discard، batching و OS tuning جزو این اصلاح نیستند.۲۵فایل تولیدی `internal/core`/`internal/wire` همچنان با مرجع پین‌شدهٔ `v1.3.0` در `4ac9974e6a55fb84804657ee181d6f4ab324aa2f` برابرند.

## شواهد صحت

- آزمون اولیهٔ timeout با writer معطل، رقابت نتیجه/خطای داخلی و پاسخ حین Stop موفق بود.
- پنج آزمون اصلی جدید، هفت برگ: heap با deadlineهای تکراری و حذف تصادفی/ریشه/میانی، index و پاک‌شدن backing slots، تکرار reuse، اعلان بدون allocation و جدایی نشست‌ها، coalescing، generation مشاهده‌گر، deadline زودتر/لغو و سه گروه worker. در relay، سه worker از قبل موجود باید پیش از بازگشت هیچ‌کدام وارد callback شوند؛ لغو graceful، توقف قطعی و callback پس از Stop نیز آزموده می‌شوند. race/shuffle×20 موفق.
- آزمون‌های کامل runtime و API عمومی:۱۶۵آزمون اصلی/۸۷۶برگ Test و یک Example؛۹۸۶مسیر Test/Example در اجرای عادی گذشتند. race/shuffle با seed=20261228 و count=20:۳۳۰۰اجرای Test اصلی/۱۷۵۲۰برگ و یک Example، بدون fail/skip. Example در `go test -count=20` یک‌بار اجرا می‌شود و در شمار تکرار۲۰ضرب نشده است.
- `make ci` موفق: gofmt، vet، آزمون uncached، race، coverage/example smoke و golden پین‌شدهٔ C++؛ این golden، اجرای C++ زنده نیست.
- ابزار R5، race/shuffle×20،۶۶آزمون Python، هفت smoke فرایندی با تطبیق raw و آزمون race ماژول `examples/cluster` موفق. diagnostic pacing اپت‌این در اجرای معمول عمداً skip است؛ صفر skip برای کل ابزار ادعا نمی‌شود.
- یک بازبینی مستقل read-only روی۹فایل تولیدی و مسیرهای مرتبط، ایراد concrete تأییدشده نیافت؛ این بررسی ایستا اثبات نبود باگ نیست. نتیجه در `artifacts/r5-runtime-wake-fix-20261228-v2/review.md` محفوظ است.

### شکست‌ها و اصلاح محیط/آزمون، بدون پنهان‌سازی

۱. capture-v1 در `TestPhase4InternalBindBoundaries/client/v1/bind.read` با `manual retry after Bind fault: neta: bind rejected` شکست خورد. گزارش محلی fault، پایان cleanup رزرو شناسه در peer را تأیید نمی‌کند؛ آزمون فقط مالک خطادار را انتظار می‌کشید. انتظار صریح `remote.preBind==0 && len(remote.entries)==0` پیش از retry اضافه شد. سیاست واقعی Bind/رد شناسهٔ تکراری تغییر نکرد و هیچ assertion حذف/skip نشد. بازتولید۱۰۰تایی race قبل از اصلاح آزمون، شکست را تکرار نکرد؛ بنابراین deterministic بودن شکست قبلی ادعا نمی‌شود. آزمون کامل عادی و race×20 پس از همگام‌سازی گذشتند. آزمون fault-race که زمان یک pending را مستقیم جابه‌جا می‌کند نیز اکنون زیر همان قفل‌ها عضویت heap را remove/reinsert می‌کند؛ settlement همچنان توسط timer تولیدی است.

۲. capture-v2، runtime و race را گذراند ولی `make ci` در vet متوقف شد: Go برخلاف `.gitignore`، wrapperهای overlay-only در `artifacts/r5-tcp-diagnose-20261228` و مسیر profiling جدید را بستهٔ مستقل می‌دید (`undefined: parse`). دو پوشهٔ clock-overlay نیز به همین discovery تعلق داشتند. در چهار پوشهٔ تشخیصی، فایل `go.mod` مرزی با module عمومیِ ساختگی `example.invalid/r5-diagnostic-artifacts` اضافه شد؛ source، raw، profile و باینری تاریخی حذف/ویرایش نشدند. ledger: `artifact-isolation.json`. اجرای root همچنان همهٔ بسته‌های واقعی را بررسی می‌کند؛ پوشه‌های صرفاً overlay، بستهٔ محصول نیستند. capture-v3 ابزار/CI/smoke کامل را گذراند و ورودی‌های ساختش دقیقاً با runtime/race موفق v2 برابرند. شکست‌های v1/v2 و logهایشان محفوظ‌اند؛ آن دو manifest به‌تنهایی PASS نامیده نشده‌اند.

### فرمان‌های اصلی

```bash
PATH=/usr/local/go/bin:$PATH GOCACHE=/tmp/neta-go-gocache GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=2 go test -json -count=1 -timeout=120s ./internal/gofirst .
```

```bash
PATH=/usr/local/go/bin:$PATH GOCACHE=/tmp/neta-go-gocache GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=2 go test -json -race -shuffle=20261228 -count=20 -timeout=300s ./internal/gofirst .
```

```bash
PATH=/usr/local/go/bin:$PATH GOCACHE=/tmp/neta-go-gocache GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=2 python3 -I -B scripts/ci/r5-local.py --output artifacts/r5-runtime-wake-fix-tools-20261228-v3
```

فرمان آخر پوشهٔ تازه می‌خواهد؛ برای تکرار نام تازه انتخاب شود. `make ci` درون آن اجرا شده است. cluster از پوشهٔ `examples/cluster` با همان محیط و `go test -json -race -count=1 -timeout=90s ./...` اجرا شد.

### شناسه‌های صحت

- runtime عادی، UTC `15:13:53.464109–15:14:00.397773`؛ log SHA-256: `ea3409e701dd5e6020aa88b8bc22aee7d18356f05f90a029c4b452f7da20e6cd`.
- runtime race، UTC `15:14:00.402274–15:16:06.789468`؛ log SHA-256: `047738d76f30e9f5cfc5455c43aa6dbf92cb97ae63c5954853e19b9e37fab325`.
- manifest ابزار/CI نهایی: `artifacts/r5-runtime-wake-fix-tools-20261228-v3/manifest.json`، SHA-256: `3941af609642b13d3f4d93269dc90f49d7535b4a18bae9bb8702df650fe1a773`؛۲۲مرحله موفق، هفت smoke و باینری نهایی.
- logهای runtime، cluster، بازبینی و ledger دامنه در `artifacts/r5-runtime-wake-fix-20261228-v2/` هستند. artifacts ignored و محلی‌اند، نه پوش‌شده.

## سنجش TCP پس از اصلاح

**DONE_LOCAL_FIX_EVIDENCE / NOT_QUALIFIED_AS_FULL_R5.**۱۵probe از UTC `15:21:39.982447` تا `15:30:39.926728` و چهار capture پروفایل/کنترل از `15:30:39.961545` تا `15:31:15.407638` ثبت شدند. پروتکل مانند پیش است: مرجع P/M و نامزد P/M/T،۱/۱۰/۱۰۰نشست،۱۰۰هزار درخواست/ثانیه، payload=1024،۱ثانیه warmup،۵ثانیه measurement و drain≤35s. تحلیل خام هر probe پس از پایان دو فرایند انجام شد؛ CPU profile فقط پس از پایان همهٔ probeها و reconciliation آن‌ها گرفته شد. هیچ آزمون یا load مستقل دیگری هم‌زمان اجرا نشد؛ میزبان همچنان مشترک و بدون احراز isolation است، و آماده‌سازی مستندات/اسکریپت‌های این نوبت، اثبات سکوت میزبان نیست. مقایسه توصیفی و تک‌اجرایی است، نه baseline آماری یا نسبت سرعت اثبات‌شده.

### همهٔ نتایج measurement، بدون حذف شکست

هر ردیف۵۰۰۰۰۰عرضه دارد. ستون P99 جدول، کران‌بالای histogram با bin=100ns است؛ `>10000` یعنی P99 خارج از بازهٔ۱۰ms histogram، نه صفر/دادهٔ مفقود. «PASS محلی» فقط شرط‌های عددی تزریق همان مدت است، نه سلامت warmup، پذیرش شبکه یا R5.

| موتور | حالت | نشست | OK قبل | OK بعد | رد مستقیم بعد | Busy بعد | P99 تزریق قبل به بعد (µs، کران‌بالای bin) | شرط تزریق بعد |
|---|---|---:|---:|---:|---:|---:|---:|---|
| reference | P | 1 | 499167 | 499941 | 59 | 0 | 104.1 → 122.1 | رد |
| candidate | P | 1 | 254193 | 246188 | 253812 | 0 | >10000 → >10000 | رد |
| reference | M | 1 | 500000 | 499975 | 0 | 25 | 98.4 → 113.7 | رد |
| candidate | M | 1 | 185853 | 301194 | 198806 | 0 | >10000 → 3404.6 | رد |
| candidate | T | 1 | 219532 | 391434 | 108432 | 64 | >10000 → 220.2 | رد |
| reference | P | 10 | 500000 | 500000 | 0 | 0 | 59.2 → 39.9 | PASS محلی |
| candidate | P | 10 | 497691 | 500000 | 0 | 0 | 340.1 → 89.6 | PASS محلی |
| reference | M | 10 | 500000 | 500000 | 0 | 0 | 43.1 → 59.0 | PASS محلی |
| candidate | M | 10 | 497390 | 499970 | 30 | 0 | 549.5 → 153.1 | رد |
| candidate | T | 10 | 500000 | 500000 | 0 | 0 | 406.2 → 151.7 | رد |
| reference | P | 100 | 500000 | 500000 | 0 | 0 | 34.9 → 50.5 | PASS محلی |
| candidate | P | 100 | 146270 | 500000 | 0 | 0 | 211.5 → 75.0 | PASS محلی |
| reference | M | 100 | 500000 | 500000 | 0 | 0 | 34.1 → 45.1 | PASS محلی |
| candidate | M | 100 | 146676 | 500000 | 0 | 0 | 240.5 → 2855.4 | رد |
| candidate | T | 100 | 92398 | 500000 | 0 | 0 | 7957.0 → 72.1 | PASS محلی |

**Timeout جدول:** تنها T/۱ نامزد،۷۰timeout در measurement دارد؛ بنابراین ردیفش دقیقاً `391434 OK +108432 reject +64 Busy +70 Timeout=500000` است. در همهٔ ردیف‌های دیگر measurement، Timeout صفر است. مجموع نامزد۴۵۰۰۰۰۰عرضه=`3938786 OK +561080 reject +64 Busy +70 Timeout`؛ wrong/duplicate/unexpected-disconnect صفر. این مجموع در برابر قبل (`2540003 OK +1552395 reject +407602 Busy`) بهبود توصیفی دارد، ولی timeout جدید measurement و بدترشدن P/۱ یا lagِ M/۱۰۰ نباید پنهان شوند. از۹نامزد،۵measurement همه‌موفق‌اند و فقط۳حالت P/۱۰،P/۱۰۰ و T/۱۰۰ شرط تزریق را گذراندند؛ پیش از اصلاح۰از۹ بود. مرجع فعلی۴از۶شرط تزریق را گذراند، در برابر۵از۶قبل؛ اثر محیط مشترک/تک‌اجرا از نتایج جدا نشده است.

**warmupها نیز حفظ‌اند.** رد مستقیم در reference P/۱=`2410`،reference M/۱=`375`،candidate P/۱=`24616`،M/۱=`33179`،T/۱=`17416`،P/۱۰=`55` و M/۱۰=`4027` دیده شد. warmup این۱۵probe، Busy/Timeout/wrong/duplicate/unexpected-disconnect نداشت. پس measurement موفق P/۱۰، کل capture را سالم نمی‌کند. هیچ تکرار بهتر برای جایگزینی شکست‌ها انتخاب نشده است.

### T/۱۰۰ و حدود تفسیر latency

در probe اصلی T/۱۰۰،۵۰۰۰۰۰پاسخ موفق و صفر reject/Busy/Timeout ثبت شد؛ پیش از اصلاح۹۲۳۹۸موفق و۴۰۷۶۰۲Busy بود. P99 دقیق تزریق از reconciliation=`72019ns`؛ کران‌بالای histogram=`72100ns`. P99 یک‌طرفهٔ محلی روی موفق‌ها=`425783ns` و RTT=`567697ns` است. T/۱۰ نیز همهٔ۵۰۰۰۰۰را موفق کرد، اما P99 دقیق تزریق=`151617ns` و یک‌طرفه=`674257ns` بود؛ شرط۱۰۰µsتزریق رد است. در T/۱، P99 یک‌طرفهٔ موفق‌ها=`312273ns` با وجود reject/Busy/Timeout، نشان می‌دهد latency روی زیرمجموعهٔ موفق به‌تنهایی سلامت کل بار نیست.

نگاشت فقط CLOCK_MONOTONIC مشترک Linux با boot ID و time namespace برابر است؛ timestamp خام WallNS در این scope، UTC نیست. نگاشت همانی، overhead اندازه‌گیری یا صلاحیت فیزیکی را صفر نمی‌کند. همهٔ۱۵probe با گزینهٔ صریح `--same-host-monotonic` تطبیق کامل شدند. ردیف دارای خطای سلامت، `REJECT_HEALTH` است؛ ردیف سالم، به علت فقدان ورودی کامل qualification، `INCONCLUSIVE` می‌ماند. هیچ verdict قبول کامل تولید نشده است.

### پروفایل پس از اصلاح

captureهای T/۱۰۰ به‌ترتیب: CLI کنترل قبل، CPU/alloc، و CLI کنترل بعد؛ بین CPU/alloc T/۱۰۰ و کنترل بعد، CPU/alloc T/۱۰ نیز ثبت شد. هر سه T/۱۰۰، measurement با۵۰۰۰۰۰موفق و صفر رد مستقیم داشتند؛ کران‌بالای P99 تزریق به‌ترتیب۷۰٫۵،۸۱٫۰و۶۷٫۲µs بود و شرط محلی را گذراندند. CPU/alloc T/۱۰،۵۰۰۰۰۰موفق داشت اما P99 تزریق۱۰۲٫۹µs بود؛ warmup آن نیز۴۶۶رد مستقیم و۱۵۴۹Busy با۹۷۹۸۵موفق داشت، نه یک capture کاملاً سالم. این چهار capture با hash/شمارنده کنترل شدند؛ برخلاف۱۵probe اصلی، full cross-process reconciliation مجدد برای آن‌ها ادعا نمی‌شود.

در T/۱۰۰ مبدأ، stack تابع `runMessageTimers` از۱۴٫۹۹ثانیه/۴۲٫۲۰٪از۳۵٫۵۲ثانیه CPU پیشین، به۰٫۰۱ثانیه/۰٫۰۵۶٪از۱۷٫۹۷ثانیه CPU پروفایل جدید رسید. helper `nextTimerDeadlineLocked` در همان پروفایل۰٫۰۸ثانیه/۰٫۴۵٪و heap-add نمونه‌برداری‌شده۰٫۰۳ثانیه/۰٫۱۷٪داشت. این اعداد فقط stackها و نمونه‌های CPU هستند؛ هزینهٔ کل scheduling صفر نشده و درصدهای cumulative هم‌پوشان جمع نمی‌شوند. تعداد پاسخ موفق و مسیرهای اجرا نیز قبل/بعد یکسان نبودند، پس این نسبت، نسبت سرعت کل runtime نیست.

در مقصد T/۱۰۰، `Mutex.Lock` هنوز۴٫۱۵ثانیه/۲۳٫۳۹٪و `internalIO` جمعی۷٫۷۶ثانیه/۴۳٫۷۴٪داشت؛ در مبدأ T/۱۰، clock ابزار `sharedClock.readNS` جمعی۶٫۳۰ثانیه/۳۵٫۹۰٪بود. بنابراین باقی‌ماندن قفل/IO/هزینهٔ مشاهده‌گر و failureهای کوچک‌نشست حل‌شده نامیده نمی‌شود؛ تصمیم مستقلی برای batching، scratch یا تغییر default اخذ نشده است.

استخراج نهایی از همهٔ nodeها با `go tool pprof -top -cum -nodecount=0 -nodefraction=0 -edgefraction=0` انجام شد. خروجی اولیهٔ `-nodecount=0` هنوز default nodefraction را اعمال و nodeهای کوچک را حذف می‌کرد؛ آن خروجی محفوظ است و عدم نمایش timer در آن «CPU صفر» تفسیر نشد. خروجی‌های `*.all-unfiltered-cum.txt` و `profile-summary.json` مرجع نهایی‌اند.

### بررسی۷۰timeout در T/۱

join شناسه‌های timeout در خام مبدأ با رخدادهای مقصد نشان داد۶۷شناسه Handler entry و سپس ReplyResultError داشته‌اند؛۳شناسه هیچ Handler entry نداشتند. در پایان مقصد `SessionQueueFull=67`،`BusySent=64` و `BusyDropped=3` بود؛ مبدأ `RequestTimeouts=70` و pending/credit نهایی صفر داشت. تعداد۳، هویت قطعی سه BusyDropped را ثابت نمی‌کند و raw علت خطای۶۷Reply را encode نکرده است. این شاهد یک failure واقعی زیر بار و هم‌خانواده با خطر overload/ReplyError تشخیص قبلی است، نه اثبات انحصاری علت هر timeout یا اجازهٔ نسبت‌دادن آن به گم‌شدن شبکه. این حالت همچنان `REJECT_HEALTH` است؛ no-leak یا سلامت دوام از snapshot پایانی نتیجه نمی‌شود. ledger: `t1-timeout-audit.json`.

### فرمان‌ها و ledger نهایی

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B scripts/qualification/r5_single_host.py --mode probe --binary artifacts/r5-runtime-wake-fix-tools-20261228-v3/r5 --output artifacts/r5-runtime-wake-fix-probe-20261228 --seconds 5 --gomaxprocs 6
```

برای تکرار، output/run-id تازه لازم است. profiling با Go test overlay فقط wrapperی برای `parse(args)` و `run(ctx, options)` افزود؛ CLI/runtime در overlay تغییر نکرد. wrapper آرگومان JSON را از `NETA_R5_DIAGNOSTIC_ARGS` می‌خواند و profiling بومی Go test فعال است. ساخت با `go test -c -overlay ... -o ... ./cmd/r5` و اجرای `-test.run=^TestTCPDiagnosticRun$ -test.count=1 -test.timeout=90s -test.cpuprofile=... -test.memprofile=...` انجام شد. مسیرها/argv کامل در `capture.py` و resultها محفوظ‌اند. باینری diagnostic،۸۰۱۵۰۶۶بایت، SHA=`8b02d013559c24e40eff0b936288bd0186e3719b715aef0baea4778f7ea8ce43`.

- probe result: `artifacts/r5-runtime-wake-fix-probe-20261228/result.json`، SHA=`a2a51dbd6b7bf85a2b79ec6bdf2f692999bbee61aed008fbe2f9e86a8eb35b73`.
- profile result: `artifacts/r5-runtime-wake-fix-profile-20261228/result.json`، SHA=`78e9426116638b0fc7786c20bbe11dd2b67d68a3c587dd1d9b4fcbef51d80a9d`.
- verifier نهایی: `artifacts/r5-runtime-wake-fix-20261228-v2/verification-final.json`، SHA=`d074b2ce79f0aca7ba8ff553f31d9d378536af087c49414bf021d12567b72504`؛۲۵۴ورودی برابر،۱۵probe و۴profile/control،۳۸فرایند با exit=0، افت recorder و خطای نوشتن صفر،۱۱۴فایل acquisition به‌علاوهٔ۳۸manifest (جمع۱۵۲) و۸profile مستقل hash شدند. exit=0 به معنی سلامت بار نیست.
- `comparison.json`/`comparison-table.md`،`profile-summary.json` و auditهای timeout/warmup در پوشهٔ correctness-v2 بالا هستند. ابزارها۴۵Go اصلی/۶۴برگ موفق،۱skip اپت‌این؛ race ابزار۹۰۰اصلی/۱۲۸۰برگ،۲۰skip همان diagnostic دارند.۶۶Python و cluster race (۲آزمون) موفق‌اند.
- preflight جدید:۲۴۷۲۲۰۹۷۳۵۶۸بایت داده و۱۳۲۳۰۸۲۲۶۰۴۸بایت scratch آزاد، در برابر۱۱۱۹۳۶۰۰۰۰۰۰۰بایت raw و۶۹۱۲۰۰۰۰۰۰۰۰بایت scratch لازم، با۱۰GiBحاشیه روی هر فایل‌سیستم؛ اجرای کامل هنوز `FULL_MATRIX_BLOCKED_STORAGE` است.

دو به‌روزرسانی خلاصهٔ دستورالعمل در `.claude/CLAUDE.md` و `.claude/context/workflow-rules.md` توسط محدودیت مجوز ابزار رد شدند و تکرار یا با مسیر دیگری دور زده نشدند. اسناد اصلی `.codex` و خلاصهٔ وضعیت پروژه ثبت می‌شوند؛ این دو فایل راهنما نیاز به تأیید جداگانه دارند.

## مرز پذیرش

این اصلاح و شواهد صحت محلی، جای۷۵اجرای کامل، دوام دوساعتهٔ۷۲۰میلیون درخواست، بودجهٔ ذخیره‌سازی، محیط اختصاصی و تصمیم انتشار نیست. GF-602/603 کامل OPEN، GF-604 فنی HOLD،۱۰Gb/s دومیزبانی BACKLOG و Performance Gate DISABLED می‌مانند. کامیت/پوش، PR/merge، تگ، انتشار یا دست‌کاری OS انجام نشده‌اند؛ همهٔ کار قبلی در working tree حفظ است.
