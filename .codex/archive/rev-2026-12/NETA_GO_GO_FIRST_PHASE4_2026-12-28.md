# Go-first — آغاز فاز ۴، رفتار قابل مشاهدهٔ برنامه (۴۰۱ تا ۴۲۵)

تاریخ ثبت: ۲۰۲۶-۱۲-۲۸. مجوز اجرا: `.codex/DECISION_LOG.md` §106، مطابق دستور صاحب پروژه «فاز چهارم رو از ردیف ۴۰۱ تا 425طبق برنامه مصوب شروع کن». قراردادهای D-001 تا D-079 و معیارهای برنامه تغییر نکرده‌اند.

## وضعیت

**IN_PROGRESS — پذیرش نهایی فاز ۴ هنوز اعلام نشده است.** کار از شاخهٔ پاک و همگام `docs/go-first-design-20261223` در HEAD `665dcdc3f582fdcf1c8b2531f5da03f40492b22b` آغاز شد. ردیف‌های ۴۰۱ تا ۴۲۵ تا راستی‌آزمایی نهایی و تکمیل محدودهٔ خطای داخلی باز می‌مانند. نتیجهٔ آزمون‌های یک زیرمجموعه، شاهد آمادگی کل runtime یا بستن خودکار فازهای بعد نیست.

- شواهد این گام روی **HEAD به‌اضافهٔ working tree** ثبت شدند. صاحب پروژه در ۲۰۲۶-۱۲-۲۸ کامیت/پوش WIP و اطلاعات ادامه را مجاز کردند؛ ثبت مجوز در ابتدای HANDOFF است و SHA و نتیجهٔ عملیات از Git بررسی می‌شود. این ذخیره وضعیت IN_PROGRESS را تغییر نمی‌دهد.
- مرجع `v1.3.0` در `4ac9974e6a55fb84804657ee181d6f4ab324aa2f` و تمام تگ‌ها تغییرناپذیرند.
- موتور مرجع `internal/core`، کدک `internal/wire`، API عمومی، wire و پیش‌فرض‌ها تغییر نکردند.
- هیچ PR، انتشار، تغییر C++ یا اجرای سنگین انجام نشده است. Performance Gate **DISABLED**، کارایی/R5 **NOT_RUN** و C++ زنده **NOT_CHECKED** باقی‌اند.

## پیاده‌سازی این گام

- `internal/gofirst/message_internal.go`: ثبت رخداد داخلی با علت قابل تشخیص توسط `errors.Is`، Stack فقط در گزارش، مسئولیت مستقل تحویل و مرزهای بدون اجرای Callback برنامه.
- Reader: دریافت/تجزیهٔ header، خواندن بدنه و discard محدود در مرزهای امن و خارج از قفل‌ها. Writer: نوشتن قاب خارج از قفل‌ها. این نقاط فقط دادهٔ محلی قاب/انتقال را تغییر می‌دهند و دامنهٔ نشست در آن‌ها مشخص است.
- Reply/SendResponse: خطای encoder پیش از تغییر اعتبار و صف مهار می‌شود؛ قفل‌ها پیش از قطع و گزارش آزاد می‌شوند. علت داخلی پیش از آزادسازی ثبت می‌شود تا رقابت خطای ثانویه و پذیرش دوباره، علت اصلی را جایگزین نکنند.
- Accept: خطای داخلی در مرز مالک، بدون انتساب ساختگی به نشست، فعالیت همان Owner را متوقف می‌کند. علت نهایی مشترک پیش از بستن ارتباط‌ها ثبت می‌شود؛ Writer بعد از توقف Owner قاب تازه‌ای برنمی‌دارد.
- Lifecycle: صف گزارش مستقل از اعتبار OnClose، با سقف صف برابر CloseSlots و نوبت‌دهی بین دو صف. `WaitCallbacks` مسئولیت گزارش ثبت‌شده را نیز می‌شمارد. Callbackهای برنامه، از جمله OnInternalError، داخل recover کتابخانه اجرا نمی‌شوند.
- هیچ پاسخ دوم، replay یا تغییر نتیجهٔ قطعی قبلی از مسیر خطای داخلی ساخته نمی‌شود.

**مرز فعلی:** recover عام روی کد دارای قفل و حسابداری نیمه‌تغییریافته اضافه نشده است؛ چنین recoverی بدون احراز سلامت، مهار امن نیست. این گام پوشش مرزهای امن مشخص‌شده را نشان می‌دهد، نه پوشش همهٔ محل‌های panic احتمالی در Worker/Timer/Bind یا اثبات سلامت پس از خرابی دلخواه مشترک. زیرساخت گزارش هنوز پذیرش اشباع D-077 ندارد: تولیدکنندهٔ منتظر صف گزارش در شمار producerهای transport باقی می‌ماند؛ در اشباع، استقلال Stop از تحویل گزارش هنوز برقرار/اثبات‌شده نیست. محدود بودن تعداد تولیدکنندگانِ منتظر در پذیرش نسل‌های پی‌درپی نیز باید جدا تکمیل شود. معیارهای فاز ۵، به‌ویژه ۵۰۶ تا ۵۰۹، ۵۱۵ تا ۵۱۶ و ۵۲۷، **OPEN** می‌مانند. این محدودیت‌ها باید پیش از ادعای آمادگی کامل خطای داخلی رفع شوند.

## نگاشت آزمون‌ها به ردیف‌ها

تمام فایل‌های زیر تازه‌اند؛ آزمون‌های قبلی برای سازگار کردن نتیجه دستکاری نشده‌اند. ساخت عمومی، Bind واقعی و socket کنترل‌شده استفاده شده است. مشاهدهٔ داخلی برای حسابداری و تزریق باریک Sequence/موعد timer/نقطهٔ fault است، نه جایگزین کردن نتیجهٔ درخواست.

| ردیف | آزمون‌ها و شاهد موجود |
| --- | --- |
| ۴۰۱ | `TestPhase4ConcurrencyTransportWinnerRaces` و `ResultWinnerRaces`؛ صف/نوشتن/انتظار، پاسخ/لغو/موعد/Close، نتیجهٔ یکتا و LateResponses |
| ۴۰۲ | `CompletionOrderingAndSync` و `CompletionOverlap`؛ ترتیب ۳،۲،۱، Sync داخل Completion با concurrency=1 و هم‌پوشانی مجاز |
| ۴۰۳ | `WorkerIsolationRetirement`؛ اشباع مستقل سه گروه، پیشرفت دو گروه دیگر، بازنشستگی واقعی و کار پس از بازنشستگی |
| ۴۰۴ | `TestPhase4OwnershipImmediateAndSavedRoutes`، `SavedRepliesAndRepeatedSequence` و `SavedHandlesDoNotRetainClosedEntryOrPayload`؛ Reply/Token و finalizer روی entry و Payload واقعی ۲۵۶ KiB |
| ۴۰۵ | `test/phase4/example_test.go`، `Example_delayedResponse`؛ API ریشه، پاسخ تأخیری، خطا و مسئولیت جلوگیری از پاسخ تکراری |
| ۴۰۶ | `TestPhase4ConcurrencyAsyncSlots/session` و `/owner`؛ ظرفیت۲، concurrency۱، رد سوم، Sync در Callback و عمر جداگانهٔ Pending/AsyncSlots |
| ۴۰۷ | `TestPhase4OptionsIndependentCapacity`، `OversizeAndSettledCancellation`، `ReservationShrinksAtHeader`، `AsyncConsumerCredit`؛ سهمیهٔ مستقل و آزادسازی دقیق |
| ۴۰۸ | `TestPhase4ConcurrencySequenceWrapAndReuse`؛ شماره۱ فعال، انتهای uint32 و صفر، ۱۶ پذیرش هم‌زمان، پاسخ قدیمی قبل/بعد از reuse بدون Bind دوباره |
| ۴۰۹ | `TestPhase4OwnershipSavedRepliesAndRepeatedSequence`؛ هر دو مسیر، مالک نادرست، بسته شدن و نسل جایگزین؛ duplicate prevention تعهد برنامه است |
| ۴۱۰ | `SavedHandlesDoNotRetainClosedEntryOrPayload`، `InboundSequenceHistoryBounded` و `DelayedResponseDuringStop`؛ نگهداری جداگانهٔ Reply/Token و آزادشدنی بودن entry/payload |
| ۴۱۱ | `FiveInputCopies` و `LocalRejectionDoesNotRetainInput`؛ پنج عملیات، تغییر فوری ورودی، Writer معطل و اعتبار دو سطح تا پایان استفاده |
| ۴۱۲ | `ReceivedPayloadCanOutliveConnection` و `CallbackCreditsEndWithLibraryUse`؛ نگهداری خود Payload بدون copy/Release، ترافیک بعدی و Close |
| ۴۱۳ | `ApplicationPanicCleanup` و `UnrecoveredApplicationPanicsEscape`؛ سه گروه، recover برنامه و فرایندهای جدا، پاک‌سازی و نبود تکرار |
| ۴۱۴ | آزمون‌های ورودی/ظرفیت قبلی + `TestPhase4InternalReaderRequestCause` و `ReplyDoesNotRequireApplicationRecover`؛ تزریق مستقل و Reply داخل OnRequest بدون recover برنامه؛ فقط مرزهای امن این گام |
| ۴۱۵ | `InternalReaderRequestCause` و `InternalOwnerRequestCause`؛ Sync/Async × با/بدون گزارش × NotSent/Unknown. `InternalFinalizationRaces`؛ پاسخ/لغو/timer پیش، پس و هم‌زمان با خطای مالک. `InternalQueuedCompletionRemainsFinal` و `InternalOrdinaryDisconnectDoesNotReport` |
| ۴۱۶ | `TestPhase4OptionsLimitsMatrix`؛ Client/Connection/Server × Sync/Async × V1/V2، سقف‌های مستقل هم‌زمان و درخواست بعدی بدون گزینه |
| ۴۱۷ | `LocalRejections`؛ مقادیر برابر، متفاوت در دو ترتیب و بیش از دو گزینه؛ hook پیش از مرز رزرو، بدون ارسال/Callback |
| ۴۱۸ | `LimitsMatrix` و `LocalRejections`؛ ۱،۹،۴۰۹۶،۱۰۴۸۵۶۶ + سرآیند۱۰، پاسخ خالی و دقیقاً سقف، صفر و۱۰۴۸۵۷۷ نامعتبر |
| ۴۱۹ | `LimitsMatrix`؛ پیش‌فرض و سقف صریح، قاب دقیقاً۱ MiB در هر دو نسخه/سه گیرنده/دو مسیر. `LocalRejections`؛ هر ده مقدار نامعتبر |
| ۴۲۰ | `InternalReaderRequestCause`؛ علت panic یکسان و As/Is مستقیم و پوشانده‌شده در دو وضعیت ارسال. `InternalErrorWithoutRequestMetadata`؛ خطای ساده وضعیت ارسال اختراع نمی‌کند |
| ۴۲۱ | `IndependentCapacity`، `MissingDestination`، `LocalRejections` و `AcceptedQueuedCancellation`؛ رد مستقیم بدون Callback در برابر نتیجهٔ درخواست پذیرفته‌شده |
| ۴۲۲ | `OversizeAndSettledCancellation`؛ ۴۰۹۶ در برابر۴۰۹۷، Unknown/ErrResponseTooLarge، discard حداکثر۴۰۹۶، اتصال و قاب بعدی، حفظ برندهٔ لغو/موعد |
| ۴۲۳ | `TestPhase4ConcurrencyAcceptedContextStages`، `QueuedCompletionImmutable` و آزمون‌های رقابت؛ لغو/موعد در سه مرحله، نوشتن جاری متوقف نمی‌شود |
| ۴۲۴ | `TestPhase4OptionsLocalRejections` و `AdmissionCancellation`؛ Context پیش از پذیرش و ۲۴ رقابت در هر گیرنده، عدم جمع رد مستقیم و Callback |
| ۴۲۵ | `TestPhase4ConcurrencyOnBoundBarrier` و `OnBoundAbsentAndStop`؛ دو نقش، Busy، ادامهٔ Sync/Enquire، نشست مستقل Server، نبود OnBound و Stop |

پیشوندهای کوتاه‌شدهٔ جدول متعلق به `TestPhase4Concurrency*`، `TestPhase4Ownership*`، `TestPhase4Options*` و `TestPhase4Internal*` هستند. ترتیب‌های علّی با کانال/مشاهدهٔ وضعیت کنترل می‌شوند؛ timerها برای رخداد واقعی deadline/retirement استفاده شده‌اند. GC/finalizer با timeout محدود آزموده می‌شود، نه بر اساس آستانهٔ متغیر heap سراسری.

## ثبت دروازه‌ها

**PASS_LOCAL_PHASE4_CHECKS؛ پذیرش فاز همچنان OPEN_PENDING_REVIEW.** هر هفت مرحله با exit code صفر تمام شد. راستی‌آزمای مستقل پس از پایان، تمام هش‌ها، ثبات ۱۹۸ ورودی، برابری رخدادهای run/pass و نبود skip/fail را تأیید کرد. تمام ۳۸ نام آزمون فاز ۴ با source تطبیق داده شدند. این عبور از دروازه‌ها نواقص دامنهٔ مهار/اشباع گزارش را که بالاتر آمده برطرف یا پذیرفته‌شده نمی‌کند.

- HEAD پایه: `665dcdc3f582fdcf1c8b2531f5da03f40492b22b` + working tree؛ **نه کد یک HEAD نهایی یا PR**.
- اثرانگشت ۱۹۸ ورودی: `690d0ef962c746563d0a58b6bfc09d7da23120ab86c8b969f8404330a3bac70a`.
- SHA256 manifest: `7baa25136e17e10ec94f71a2ba061bbf9b6a1a6e21a3fddc928e618d3bf78744`.
- SHA256 runner: `abc35581ed0e4ceaed90dee98533c29065ff7e9a81cc0768c92186529eabfca3`.
- UTC آغاز: `2026-12-28T00:10:43.915903+00:00`؛ پایان: `2026-12-28T00:15:40.028145+00:00`.
- Go: `go1.27.1 linux/amd64`، Linux WSL2. docs پس از اجرا در اثرانگشت ورودی ساخت نیستند.

| مرحله | نتیجه و شمارش | SHA256 خروجی |
| --- | --- | --- |
| focused | PASS؛ ۳۸ آزمون اصلی / ۴۸۰ برگ، بدون skip/fail | `e57312ca47575a08d19d3b6352a9b06eeddcb696ba1376bd1330f6d795568329` |
| race-shuffle | PASS؛ آزمون‌ها ×20: ۲۹۸۰ اصلی / ۱۷۴۸۰ برگ؛ مثال عمومی جدا یک بار موفق، جمع رخدادها ۲۹۸۱ / ۱۷۴۸۱؛ بدون skip/fail/race | `a684f26c84c1ece636203aac4ef532cd04737773b2fa52a4ac4d6ba2481a6bb1` |
| make-ci | PASS؛ format/vet/uncached unit/race/coverage/smoke/C++ golden؛ پوشش gofirst برابر۹۰٫۴٪ | `675d1defee9c5fbf69c002496500409cc753d80ac52426adf362d2fb31120730` |
| capture-tool-tests | PASS؛ پنج آزمون ابزار | `1683faffcdfbe110d76dbff5223ec6c50e28683becee8feb448717707418bee4` |
| cluster-race | PASS؛ e2e با race | `33c4ed63929f7fd82c27233018c6581a623f93b7c40f1e6f8f1fed9cb1202400` |
| custom-logger-build | PASS؛ فقط build، بدون test file | `f193e2e72f0272c0be3037fdfece2ce8f8ef886311e4afb1d0166b593de79dea` |
| example-dev-smoke | PASS؛ ۱۲ build/جفت loopback و restart/reconnect واقعی پس از قطع ناگهانی Server | `b341ac62df804a10c458587564505b38035199afe68b3464f07af4472452626d` |

در Go، `-count=20` آزمون‌ها را تکرار می‌کند، نه مثال‌ها را. `Example_delayedResponse` در بستهٔ `test/phase4` یک بار اجرا شد؛ همهٔ Testها و زیرآزمون‌ها دقیقاً۲۰ run/pass دارند. بخش اختصاصی فاز۴ در اجرای تکراری ۷۶۰ آزمون اصلی / ۹۶۰۰ برگ است. راستی‌آزمای اول به‌اشتباه از Example نیز۲۰ تکرار انتظار داشت و assertion شکست خورد؛ پس از بررسی JSON، قاعدهٔ شمارش verifier اصلاح و دوباره موفق شد. هیچ آزمون محصولی حذف/تضعیف نشد و این شکست verifier در آمار PASS محصول پنهان نشده است.

- Runner محلی: `artifacts/go-first-phase4-20261228-work/capture.py`
- مقصد تازهٔ شواهد: `artifacts/go-first-phase4-20261228-checks/`
- محیط: `PATH=/usr/local/go/bin:$PATH`، `GOWORK=off`، `GOPROXY=off`، `GOTOOLCHAIN=local`، `GOMAXPROCS=2`.
- ورودی‌ها: Go، go.mod/go.sum، Makefile، scripts/ci و testdata، شامل tracked و untracked غیرignored؛ هر مسیر به SHA256 بایت‌هایش. اثرانگشت کلی، SHA256 از JSON مرتب با `sort_keys=True` و `separators=(',', ':')` است.
- Runner مقصد قبلی را بازنویسی نمی‌کند؛ همهٔ فرمان‌ها، خروجی، exit code، زمان UTC، اثرانگشت ورودی‌ها و شمارش آزمون JSON را نگه می‌دارد. موفقیت ابزار به‌تنهایی به معنای پذیرش فاز نیست.
- artifacts محلی ignored هستند و به Git افزوده نمی‌شوند. این گزارش فرمان‌ها و محدودیت‌ها را برای ادامهٔ مستقل حفظ می‌کند.

### فرمان‌های ثبت‌شده

همه با محیط بالا:

```bash
go test -json -count=1 -timeout=180s ./internal/gofirst -run '^TestPhase4'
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

### سابقهٔ توسعه، نه شاهد نهایی

دو اجرای اولیهٔ کل بسته در زمان ویرایش هم‌زمان، به دلیل import/متغیر استفاده‌نشده در فایل‌های تازه و سپس نام نادرست `conn.ID` در آزمون داخلی، در مرحلهٔ build متوقف شدند. این خطاهای ساخت رفع شدند؛ آزمون‌ها پنهان، skip یا حذف نشدند. آزمون‌های متمرکز عامل‌ها و اجرای داخلی race/shuffle ×5 پس از اصلاح موفق شدند؛ شواهد تجمیعی باید مستقلاً بررسی شوند.

## ادامه

۱. ثبت تجمیعی و راستی‌آزمای مستقل تمام شدند؛ هیچ کار پس‌زمینه‌ای از این نوبت باقی نیست. اجرای `python3 -I -B artifacts/go-first-phase4-20261228-work/verify.py` روی همین فایل‌ها دوباره باید موفق شود؛ پس از هر تغییر کد، شواهد این گام شاهد نسخهٔ جدید نیستند.
۲. گام بعد، تکمیل مرزهای خطای داخلی و تحویل گزارش است: پیش از هر recover تازه، قفل/منابعی که در unwind آزاد می‌شوند و امکان احراز سلامت مشترک مشخص شود؛ سپس producer/report/Stop طبق محدودیت بالا اصلاح و با آزمون اشباع کنترل‌شده بررسی شود. این کار به معنی بستن یا شروع خودکار کل فاز ۵ نیست؛ اگر برای اصلاح، محدودهٔ تازه‌ای خارج از §106 لازم شد، تصمیم صاحب پروژه لازم است.
۳. سپس ثبت نهایی پذیرش فاز ۴ روی ورودی‌های ثابت انجام و فقط ردیفی که تمام معیار خودش و شواهد کامل دارد در TASKS و برنامه بسته شود؛ وضعیت جاری فاز ۴ تا آن زمان IN_PROGRESS است. بستن عددی همهٔ ردیف‌ها صرفاً به اتکای عبور make ci مجاز نیست.
۴. بدون دستور تازه، کامیت/پوش، PR/انتشار، تغییر تگ و اجرای سنگین انجام نشود.
