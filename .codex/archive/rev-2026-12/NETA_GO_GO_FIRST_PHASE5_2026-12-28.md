# Go-first — پذیرش محلی فاز ۵، توقف، بازیابی و قطع (۵۰۱ تا ۵۲۷)

**اصلاح شمارش برگ در فاز۶ (۲۰۲۶-۱۲-۲۸):** برگ صحیح focused برابر150 و race×20 همراه Example برابر19901 است. شمارش قبلی parentهای ضمنی نام Test دارای slash را کامل لحاظ نمی‌کرد؛ تعداد آزمون اصلی، تمام run/passها و hash logها ثابت‌اند. manifest تاریخی تغییر نکرده است. [شرح و اصلاحیهٔ متصل به شواهد](NETA_GO_GO_FIRST_PHASE6_2026-12-28.md). متن پایین ثبت تاریخیِ پیش از این اصلاح آمار است.

ثبت نهایی:۲۰۲۶-۱۲-۲۸، مجوز§107 و دستور «فاز پنجم رو از ردیف۵۰۱تا۵۲۷طبق برنامه مصوب شروع کن». **PASS_LOCAL_PHASE5_ACCEPTANCE؛ هر۲۷معیار بسته شد.** فاز۶ و چهار ردیف۶۰۱تا۶۰۴ همچنان بازند. کد و مدارک فاز۴ حفظ شدند؛ `.vscode/` دست‌نخورده ماند. هیچ کامیت، پوش، PR، انتشار، تغییر تگ/C++ یا اجرای سنگین انجام نشد.

## نسخه و حکم شواهد

- HEAD پایه: `fc49273a9af043dc98738d407617dc9a6f28fa59`، شاخه `docs/go-first-design-20261223` + working tree فاز۴و۵؛ شاهد SHA کامیت نهایی/PR نیست.
- 244 ورودی ثابت؛ SHA256 هویت ورودی‌ها `e8186fd1434ae3bc505a257249631389f11d38d5790f0a25d484e61b0a7a4e8e`.
- SHA256 manifest: `5753f12bede6b724cbea499e5cf7980e6ecf691626f7961df205613422bd395d`؛ مقصد `artifacts/go-first-phase5-20261228-final-v2/`.
- UTC `2026-12-28T07:12:42.621001+00:00` تا `2026-12-28T07:15:53.973459+00:00`؛ Go `go version go1.27.4 linux/amd64`.
- focused: 20 اصلی/160 برگ. race/shuffle×20: 3501 اصلی/21081 برگ با Example یک‌باره. سهم TestPhase5: 400 اصلی/3200 برگ؛ همهٔ Testها دقیقاً۲۰ run/pass، Example یک بار، صفر skip/fail/race.
- تمام exit codeها، هش logها، شمارش مستقیم رخدادهای JSON، تطبیق نام آزمون‌ها با source، ثبات ورودی‌ها و برابری hash فایل‌های فعلی پس از پایان جداگانه بررسی شدند. مستندات پس از آزمون جزء ورودی ساخت نیستند.
- R5/کارایی NOT_RUN، C++ زنده NOT_CHECKED و Performance Gate DISABLED. C++ golden داخل make ci شاهد محلی codec است و جای تبادل زنده نیست.

## تغییر و روش آزمون

- Reconnect از همان Timer و `rand/v2` در حالت عادی استفاده می‌کند. وابستگی اختیاری و خصوصی هر Owner برای wait/Jitter، آزمون ساعت کنترل‌شده را بدون تغییر API/پیش‌فرض ممکن می‌کند. لغو Owner پیش از انتظار و پس از شکست Dial بررسی می‌شود تا Stop انتظار بعدی نسازد. اعلان تغییر حسابداری هنگام شروع Dial و Accept اضافه شد.
- خطای داخلی طبقه‌بندی‌شدهٔ مشترک (`internalFault`) در مرز بازیابی امن به ScopeOwner ارتقا می‌یابد، حتی اگر در Reader رخ دهد. هویت نشست مرتبط حفظ می‌شود. در حالت frame-local با سلامت مشترک معلوم، ScopeConnection حفظ می‌شود. تست shared-damaged و shared-unknown دو علت مستقل از همین مسیر دارند؛ تست۱۰۰نشستی محدودشدن دامنه و ادامهٔ۹۹roundtrip را می‌سنجد.
- **حد تزریق و نتیجه:** خرابی مشترک در آزمون از نشانگر داخلیِ قابل‌مهار در مرز امن تزریق می‌شود؛ حافظهٔ Go یا حسابداری نیمه‌به‌روزشده عمداً خراب و سپس تعمیر نمی‌شود. این پذیرش سیاست دامنه/قطع در مرزهای قابل‌مهار را ثابت می‌کند، نه بازیابی خطاهای مهلک runtime، مهار دلخواه زیر قفل یا تعمیر heap خراب. Callbackهای برنامه بیرون recover هستند.
- hook خصوصی و ثابت برای توقف آزمون بین برداشت و آغاز Application/Completion/OnClose/گزارش و پیش از انتشار OnClose اضافه شد. hook نه نتیجه و نه شمار منابع را جعل می‌کند؛ کار و قطع واقعی از API/pipe می‌گذرند. مسئولیت‌های قبلی تا پایان واقعی حفظ می‌شوند.
- Contextهای کنترل‌شده، تقدم منطقی۱۰s/۱s/۲s/۴s و رقابت لغو/انقضا را با Done/Err واقعیِ همان Context و بدون خواب دیواری ده‌ثانیه‌ای بازسازی می‌کنند. انتظارهای عمومی با `context.Background()` نیز اجرا می‌شوند. ناظر بیرونی واقعی۵s جلوی آویزان‌شدن آزمون را می‌گیرد؛ این روش ادعای سنجش دقت timer سیستم‌عامل نیست.
- دو Client با پایه/سقف مستقل تا چند تلاش پس از سقف پیش می‌روند؛ pointerهای ورودی پس از ساخت تغییر و صفر می‌شوند. Jitter کمینه/میانه/بیشینه و سقف نزدیک MaxInt64 نیز بررسی می‌شود. زمان محلی Dial و Bind جدا در `ReconnectAttemptWorkSeparateFromWait` ثبت می‌شود و به سقف انتظار اضافه نمی‌شود؛ اندازه‌گیری کارایی نیست.
- تست Reply/Token عمداً یک پاسخ تکراری را فقط برای اثبات یک‌باره‌بودن حسابداری فرصت می‌فرستد؛ جلوگیری از پاسخ تکراری همچنان مسئولیت برنامه طبق D-026 است. Stop اصلی لغوشده با context.Canceled نتیجهٔ مشترک می‌دهد؛ خطای درخواست‌ها همچنان NotSent/Unknown و علت قطع مستقل دارد.
- موتور `internal/core`، کدک، API عمومی، wire، تنظیمات و پیش‌فرض‌ها تغییر نکردند. `go generate ./...` همان facade با۵۵ declaration و بدون diff تولید کرد.

## نگاشت پذیرش هر ردیف

پیشوند کوتاه نام‌ها در این جدول `TestPhase5` است مگر آنکه Phase2/3/4 صریحاً آمده باشد. شاهد مشترک همهٔ ردیف‌ها فرمان focused و race-shuffle زیر است؛ معیارهایی که از تست‌های قبلی استفاده می‌کنند در اجرای کامل package و make ci روی همین ورودی‌ها دوباره آزموده شدند. جدول فقط تعداد ردیف نیست؛ حالت/انتظار هر معیار را به آزمون مرتبط وصل می‌کند.

| ردیف | معیار | آزمون و مشاهده | نتیجه |
| --- | --- | --- | --- |
| 501 | سیاست علت‌های Reconnect، تک‌تلاشی و عدم بازپخش | `TestPhase5ReconnectCausePolicy، ReconnectActualTransportCauses، ReconnectStagesManualAndStop، InternalClientReconnectSuppression؛ Phase3OneWayNoReplayOnAutomaticRecovery` | PASS focused + race×20 |
| 502 | Stop در تمام مراحل انتقال و قطع اجباری | `TestPhase5StopTransportStages، ReconnectStagesManualAndStop؛ Phase2StopJoinsDetachedConnectionClose` | PASS focused + race×20 |
| 503 | مسئولیت تحویل در فاصلهٔ برداشت/شروع و تولید OnClose | `TestPhase5StopCallbackHandoffGaps؛ application/completion/close/report و close.publish` | PASS focused + race×20 |
| 504 | نسل‌های مکرر، نشست کند، Stopهای هم‌زمان و منابع | `TestPhase5StopRepeatedGenerationsAndSlowSessions` | PASS focused + race×20 |
| 505 | فرصت پاسخ، ورودی صف/Handler/Reply/Token و تقدم بر Unbind | `TestPhase5StopResponseOpportunities؛ Phase4OwnershipDelayedResponseDuringStop` | PASS focused + race×20 |
| 506 | قطع محلی Reader با۱۰۰نشست و ادامهٔ۹۹نشست | `TestPhase5InternalFailureScopes/server/active=true/connection؛ با و بدون گزارش، roundtrip هر۹۹نشست و پذیرش تازه` | PASS focused + race×20 |
| 507 | توقف مالک در خرابی مشترک/سلامت نامعلوم و استقلال نمونه‌ها | `TestPhase5InternalFailureScopes؛ shared-damaged/shared-unknown، Client/Server و صفر/۱/۱۰۰نشست` | PASS focused + race×20 |
| 508 | گزارش دقیق یک‌باره، هویت و رخدادهای مستقل | `TestPhase5InternalFailureScopes، InternalImmediateCutPreservesResults؛ Phase4InternalConcurrentIncidents و ReportSaturation` | PASS focused + race×20 |
| 509 | نبود Logger/Callback و جدایی panic برنامه | `TestPhase5InternalFailureScopes/report=false، InternalApplicationPanicDoesNotReport؛ Phase4InternalOrdinaryDisconnectDoesNotReport و ReportCallbackPanicsEscape` | PASS focused + race×20 |
| 510 | Context مستقل Stop بعدی و حفظ مهلت آغازکننده | `TestPhase5StopIndependentContexts؛ short-deadline/long-deadline/cancel-waiter/unbounded-primary` | PASS focused + race×20 |
| 511 | ثبات نتیجهٔ نهایی Stop متوالی و هم‌زمان | `TestPhase5StopRepeatRestartAndWaiters، StopFinalizationRaces` | PASS focused + race×20 |
| 512 | منع شروع دوبارهٔ نمونهٔ متوقف و استقلال نمونهٔ تازه | `TestPhase5StopRepeatRestartAndWaiters؛ قبل/بعد Callback و توقف عادی/اجباری؛ InternalClientReconnectSuppression برای بازیابی Client فعال` | PASS focused + race×20 |
| 513 | سه انتظار مستقل و تکرار انتظار منقضی با Context تازه | `TestPhase5StopRepeatRestartAndWaiters` | PASS focused + race×20 |
| 514 | WaitCallbacks بدون Deadline و منع انتظار برای خود | `TestPhase5StopRepeatRestartAndWaiters با Background؛ README و PUBLIC-API بخش۶ منع انتظار مستقیم/غیرمستقیم` | PASS focused + race×20 |
| 515 | قطع داخلی فوری، NotSent/Unknown و حفظ نتیجهٔ قطعی | `TestPhase5InternalImmediateCutPreservesResults؛ هر دو نقش/دامنه، Writer واقعاً معطل، صف غیرخالی، بدون نوشتن بعدی/Unbind؛ InternalFailureScopes برای ارتباط‌های سالم` | PASS focused + race×20 |
| 516 | عدم Reconnect داخلی، اتصال دستی و بازیابی قطع گذرای تازه | `TestPhase5InternalClientReconnectSuppression، InternalFailureScopes/client برای توقف کل مالک` | PASS focused + race×20 |
| 517 | Connect دستی فوری هنگام انتظار، Dial و Bind بازیابی | `TestPhase5ReconnectStagesManualAndStop و ReconnectAttemptWorkSeparateFromWait` | PASS focused + race×20 |
| 518 | سقف/Jitter مستقل دو Client و لغو مستقل | `TestPhase5ReconnectDefaultsCapsAndCopies، ReconnectJitterAndOverflow` | PASS focused + race×20 |
| 519 | پیش‌فرض۱s/۳۰s، سقف انتظار و زمان مستقل Dial/Bind | `TestPhase5ReconnectDefaultsCapsAndCopies، ReconnectAttemptWorkSeparateFromWait؛ مشاهدهٔ مدت Dial و Bind جدا در log، نه ادعای کارایی` | PASS focused + race×20 |
| 520 | اعتبارسنجی ترتیب زمان‌ها، برابری و حذف پیش‌فرض‌ها | `TestPhase5ReconnectConfigurationMatrix و ReconnectDefaultsCapsAndCopies` | PASS focused + race×20 |
| 521 | رد صفر صریح و تفاوت با nil | `TestPhase5ReconnectConfigurationMatrix؛ zero-base/zero-cap/both-zero و حذف مقدار نامعتبر` | PASS focused + race×20 |
| 522 | رد هر شش حالت زمان منفی | `TestPhase5ReconnectConfigurationMatrix؛ -1 و -1s روی هر/هر دو زمان` | PASS focused + race×20 |
| 523 | اعتبارسنجی مستقل از Enabled و نبود زمان‌بندی غیرفعال | `TestPhase5ReconnectConfigurationMatrix؛ Enabled=true/false، پیش‌فرض غیرفعال، اتصال واقعی با زمان‌های حذف‌شده و۵۰۰ms برابر` | PASS focused + race×20 |
| 524 | کپی زمان‌های سازنده و حفظ دو جدول مستقل پس از تغییر | `TestPhase5ReconnectDefaultsCapsAndCopies؛ ۲/۱۰ و۳/۱۵ثانیه سپس صفرکردن متغیرهای برنامه، تا چند تلاش پس از سقف` | PASS focused + race×20 |
| 525 | بقای فرصت پاسخ پس از Handler و رد ظرفیت، پاسخ تکراری حسابداری | `TestPhase5StopResponseOpportunities؛ Reply/Token مشترک، رد ظرفیت و retry، فرصت صفر یک‌باره با دو پاسخ عمدی، توقف بی‌پاسخ با Deadline و لغو Background` | PASS focused + race×20 |
| 526 | لغو آغازکننده، انتظار مستقل و رقابت نتیجهٔ اول | `TestPhase5StopInitiatorCancellation، StopFinalizationRaces؛ لغو/انقضا/اتمام عادی، نتیجه‌های درخواست و WaitCallbacks مستقل` | PASS focused + race×20 |
| 527 | رزرو OnClose، rollback و اشباع مستقل گزارش | `TestPhase5NotificationCloseSlotsAndRollback؛ Phase4InternalReportSaturation و ClientReportSaturation؛ نبود هر تابع و هر دو تابع` | PASS focused + race×20 |

## فرمان‌ها و بازتولید

Runner در source: `scripts/ci/go-first-phase5.py`. برای تکرار، مقصد تازه انتخاب کنید؛ مقصد موجود عمداً بازنویسی نمی‌شود. artifacts ignored و محلی‌اند؛ برای ادامه روی دستگاه دیگر به runner محلیِ artifacts وابستگی نداریم.

```bash
PATH=/usr/local/go/bin:$PATH GOCACHE=/tmp/neta-go-gocache GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=2 python3 -I -B scripts/ci/go-first-phase5.py --output artifacts/go-first-phase5-20261228-final-v2
```

ثبت نهایی با دسترسی ابزار برای TCP loopback انجام شد؛ cache قابل نوشتن در/tmp است. هفت مرحله همه exit=0 دارند. custom-logger فقط build شد؛ پنج آزمون ابزار متعلق به ابزار ثبت فاز۱ هستند و راستی‌آزمای مستقل JSON/manifest این اجرا جدا انجام شد.

| مرحله | حکم | SHA256 خروجی |
| --- | --- | --- |
| focused | PASS؛ exit=0 | `72e632253a78e19bdbbb769cf18019cc7c36c37b6366d2a8a177d99a99e8c777` |
| race-shuffle | PASS؛ exit=0 | `8ef358c833c601e8ead9f5b37c760189d360b6ba0a1bac5205ee1fc326ecbd41` |
| make-ci | PASS؛ exit=0 | `f413893556e81415ec37e3ab45cbb32026f400a20019e6c0a77d3f92b4d42c55` |
| capture-tool-tests | PASS؛ exit=0 | `2d014bb427120fb1a5014d7499096989061fd0fdf40acb471c2e2667de60e71e` |
| cluster-race | PASS؛ exit=0 | `6c33dad50395629113ba77ce7b98afe34905b7a125091e410531442c1892faf3` |
| custom-logger-build | PASS؛ exit=0 | `f193e2e72f0272c0be3037fdfece2ce8f8ef886311e4afb1d0166b593de79dea` |
| example-dev-smoke | PASS؛ exit=0 | `de4dc41e7fec8e55285d60b62056f3df9cf0048e3db51581df58f0d459f8c68a` |

فرمان هر مرحله، با محیط بالا:

```bash
go test -json -count=1 -timeout=180s ./internal/gofirst -run ^TestPhase5
```

```bash
go test -json -race -shuffle=20261228 -count=20 -timeout=300s ./internal/gofirst ./test/phase1 ./test/phase2 ./test/phase4
```

```bash
make ci
```

```bash
python3 -I -B scripts/ci/test_go_first_phase1.py
```

```bash
go -C examples/cluster test -race -count=1 ./...
```

```bash
go -C examples/custom-logger test -count=1 ./...
```

```bash
bash scripts/ci/examples-dev-smoke.sh
```

## سابقهٔ شکست‌ها و تثبیت آزمون

آزمون‌های اولیه دو اشکال fixture داشتند: انتظار صفر برای closeUsed با۹۹نشست سالم، و SystemID بلندتر از۲۰بایت که encoder آن رد می‌کرد. انتظار اعتبار به۹۹رزرو فعال اصلاح و نام fixture کوتاه شد؛ خطای encoder اکنون صریح بررسی می‌شود. اعلان آغاز Accept/Dial برای مشاهدهٔ وضعیت لازم بود و نبود آن انتظار حسابداری را معطل می‌کرد؛ اعلان اضافه شد. توقف هنگام Dial، زمان‌بندی اضافی پس از لغو را نشان داد و کد حلقه اصلاح شد.

اجرای نخست `artifacts/go-first-phase5-20261228-final/` در race×20 یک شکست داشت: `InternalImmediateCutPreservesResults/client/owner=false`، نوشتن قاب محرک روی pipe بسته. Reader گاهی پیش از قاب محرک وارد hook خطا می‌شد. آزمون اکنون با دو اعلان ورود Reader (پیش و پس از پاسخ قطعی قبلی) قبل از تحریک همگام می‌شود؛ assertionهای دامنه/نتیجه/عدم Unbind حفظ شدند. این اجرا **FAIL** است و هیچ مرحلهٔ بعدی آن شاهد پذیرش نیست. سپس آزمون‌های TestPhase5 با race/shuffle×20 دوباره موفق و تمام هفت مرحله در مقصد-v2 از نو ثبت شدند. هیچ log قبلی حذف یا بازنویسی نشد؛ شاهد نهایی فقط-v2 و اثرانگشت بالا است.

## ادامه

فازهای۱تا۵ پذیرفتهٔ محلی‌اند؛ چهار ردیف فاز۶ باز است. با دستور صاحب پروژه از۶۰۱ ادامه دهید؛ اجرای سنگین۶۰۲/۶۰۳، محیط دومیزبان، R5 و تصمیم انتشار مجوز جدا می‌خواهند. همهٔ تغییرات فاز۴و۵ و checkpointها هنوز local-only هستند؛ کامیت/پوش تازه‌ای انجام نشده است.

---

## سابقهٔ شروع فاز۵ — وضعیت زیر تاریخی است

# Go-first — فاز ۵، توقف، بازیابی و قطع (۵۰۱ تا ۵۲۷)

تاریخ شروع:۲۰۲۶-۱۲-۲۸، مجوز§107. وضعیت **IN_PROGRESS**. مبنا HEAD `fc49273a9af043dc98738d407617dc9a6f28fa59` + working tree فاز۴ با اثرانگشت `56e6325ed85dec683bcb804507c1d47fb15948a021ce2e7a34d281056e704880`؛۲۳۸ورودی پیش از تغییر دوباره تطبیق داده شدند. تمام تغییرات فاز۴ و `.vscode/` محفوظ‌اند. Commit/Push انجام نشده است.

گام نخست: آزمون سیاست علل Reconnect، کنترل زمان/Jitter و تک‌تلاشی؛ سپس آزمون‌های توقف، انتظار مستقل و دامنهٔ خرابی. ردیف‌های۵۰۱تا۵۲۷ و فاز۶ بازند؛ Performance Gate خاموش، R5 NOT_RUN و C++ زنده NOT_CHECKED.
