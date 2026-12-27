# Go-first — پایان فاز ۲: اتصال، هویت و پذیرش عمومی

تاریخ ثبت: ۲۰۲۶-۱۲-۲۸؛ زمان اجرای شواهد به UTC در ۲۰۲۶-۱۲-۲۷ است.

## حکم و دامنه

**PASS_LOCAL_PHASE2_ACCEPTANCE** — ردیف‌های **۲۰۱ تا ۲۰۹** برنامهٔ مصوب با شواهد اجرایی زیر تکمیل شدند. این حکم فقط دربارهٔ فاز ۲ است؛ فازهای ۳ تا ۶ (۶۳ ردیف) همچنان بازند. وجود کد لازم برای پذیرش پیام، Completion، Timer، Stop یا Reconnect به معنی گذراندن تمام قراردادها و رقابت‌های فازهای بعد نیست.

مجوز: `.codex/DECISION_LOG.md` §102، §103 و ادامهٔ دستور صاحب پروژه در §104. هیچ تصمیم طراحی تازه، انتشار، PR، تغییر تگ، تغییر C++ یا اجرای سنگین انجام نشده است. Performance Gate همچنان **DISABLED**؛ کارایی **NOT_RUN** و C++ زنده **NOT_CHECKED** است.

## شناسنامهٔ دقیق ورودی و شواهد

- HEAD/parent: `173530436725db9142ad865ea782c316b92caa2f`
- شاخه: `docs/go-first-design-20261223`
- مرجع تغییرناپذیر: `v1.3.0` در `4ac9974e6a55fb84804657ee181d6f4ab324aa2f`
- نسخهٔ آزموده‌شده: **HEAD به‌علاوهٔ ورودی‌های کاری ثبت‌شده**، نه یک Commit یا PR نهایی.
- اثرانگشت ورودی‌های ساخت/آزمون: `212a8490a7269c70b9de03e1c24ec86877002909db146162c8012e77e56de808`
- فهرست تک‌تک ورودی‌ها و SHA256 آن‌ها در `artifacts/go-first-phase2-public-20261228/manifest.json` است. این فهرست از فایل‌های tracked/untracked غیر ignored ساخته شد؛ Go، go.mod/go.sum، Makefile، scripts/ci و testdata را شامل می‌شود. در پایان ثبت، برابری دوبارهٔ ورودی‌ها بررسی شد. تغییرات صرفاً مستندی پس از اجرا جزو این اثرانگشت نیستند.
- SHA256 manifest: `6a0d0647eb3c244f40a22163611f8cff5df86308fa267e4a662760ab794d8194`
- محیط: `go1.27.1 linux/amd64`، `GOMAXPROCS=2`، `GOWORK=off`، `GOPROXY=off`، `GOTOOLCHAIN=local`؛ Go از `/usr/local/go/bin`.
- بازهٔ ثبت UTC: `2026-12-27T21:22:16.357574+00:00` تا `2026-12-27T21:25:41.228552+00:00`.
- ابزار بازتولید محلی و logهای کامل در همان پوشهٔ ignored قرار دارند؛ همراه Commit به Git فرستاده نمی‌شوند.

## تغییرات قابل بازبینی

- API عمومی ریشه از `internal/gofirst` تولید می‌شود: تنظیمات typed مختص نقش، Connection/ConnectionID، IncomingRequest/Reply/ResponseToken، Request/RequestAsync/SendOneWay، RequestError، Stats و گزینهٔ سقف پاسخ. هیچ shim برای گزینه‌ها و Session قدیمی افزوده نشده است.
- مالکیت Bind، Listener، OnBound/OnClose محدود، تنظیمات مستقل دو سطح و Handle جداشونده حفظ و به API عمومی وصل شدند.
- Reader و Writer مستقل، پذیرش و حسابداری صف، تطبیق پاسخ، اجرای Application و Completion مستقل، توافق Busy و کنترل‌های Enquire/Unbind برای آزمون واقعی فاز ۲ اضافه شدند.
- کنترل نسل در پذیرش زیر قفل انجام می‌شود؛ کپی Payload و رزروهای پذیرش هم‌زمان‌اند. عملیات پذیرفته‌شده به اتصال جایگزین منتقل یا بازپخش نمی‌شود.
- فرصت پاسخ از پذیرش سرآیند ورودی ثبت می‌شود تا Stop از مونتاژ بدنهٔ پذیرفته‌شده سبقت نگیرد. RequestTimeout از Writer معطل مستقل است و Timer controller جداگانه دارد.
- Stop پس از جداشدن entry نیز پایان Close و تولیدکنندگان شبکه را انتظار می‌کشد؛ WaitCallbacks مستقل است. پاک‌سازی Callback با defer انجام می‌شود، اما panic برنامه بلعیده نمی‌شود.
- مثال‌های ریشه و دو submodule با API جدید تطبیق یافتند. README جدید به‌صراحت این شاخه را unreleased می‌نامد و docs قدیمی را از قرارداد شاخه جدا می‌کند.
- `internal/core` و `internal/wire` در این گام تغییر نکردند. آزمون مستقل raw-peer فاز ۱ با API جدید تطبیق یافت، ولی نام‌ها و الزام‌های آزمون حفظ شدند. ابزار مقایسه، مصرف‌کنندهٔ مرجع را از شیء Git پین‌شدهٔ `173530436725db9142ad865ea782c316b92caa2f:test/phase1/protocol_test.go` می‌خواند؛ SHA256 آن `1424ca8b1216708ccc7c981706a6abbbe4c26068bda5b66fee65f60f597dce7a` است. در این نوبت اجرای کامل مجدد ابزار دوعکسی مرجع/working انجام نشد؛ شواهد مرجع فاز ۱ محفوظ است.

## ارتباط معیارهای پذیرش با آزمون‌ها

آزمون‌های `internal/gofirst/*_test.go` از جمله موارد زیر همگی در اجرای عادی و race/shuffle ×20 حضور دارند؛ آزمون‌های `test/phase2` از بستهٔ عمومی ریشه استفاده می‌کنند.

| ردیف | شاهد اصلی و مشاهدهٔ قابل اتکا |
| --- | --- |
| ۲۰۱ | `TestPhase2DuplicateBindReservation`، `TestPhase2FailedBindWriteReturnsReservedCredit`، `TestPhase2StopAfterHandshakeBeforePublication` و **`TestPhase2PublicStopAfterHandshakeBeforePublication`**؛ یک برنده، آزادسازی رزرو شکست‌خورده و نبود انتشار/رویداد پس از Stop در هر دو نقش. **`TestPhase2PublicCloseCallbackCreditBlocksBindBothRoles`** اعتبار واقعی OnClose را تا پایان تابع نگه می‌دارد، Bind دوم را بدون اعلان اضافی رد و پذیرش بعدی را تأیید می‌کند. |
| ۲۰۲ | `TestPhase2OldGenerationCannotAffectReplacement`، `TestPhase2DelayedCloseCallbackDoesNotRemoveReplacement` و **`TestPhase2PublicDuplicateBindPreservesLiveIdentity`**؛ رد واقعی Bind دوم به هویت یا سلامت نشست نخست آسیب نمی‌زند. `TestPhase2PublicOldReplyAndTokenCannotReachReplacement` هر دو مسیر پاسخ قدیمی و مالک نامرتبط را در هر دو نقش/V1/V2 رد می‌کند؛ نسل تازه سالم می‌ماند. |
| ۲۰۳ | `TestPhase2SlowValidatorCannotOutliveCapacity`، `TestPhase2TimedOutValidatorKeepsSlotUntilReturn`، `TestPhase2AcceptErrorAndStop`، `TestPhase2AcceptedSocketAfterStopIsClosed` و `TestPhase2AcceptClosesConnectionReturnedWithError`؛ ظرفیت تولیدکننده تا پایان واقعی حفظ، اتصال دیررس بسته و انتشار دیررس رد می‌شود. `TestPhase2BindConfigCopiesMutableInputs` و `TestPhase2RoleConstructorsCopyBindingAndSettings` کپی ورودی‌ها را می‌سنجند. |
| ۲۰۴ | `TestPhase2PublicInboundByteValidationBeforeIO` حداقل یک بایت کمتر از ۱ MiB را برای هر دو سقف/نقش پیش از IO رد می‌کند؛ `TestPhase2PublicMaximumFrameAcceptedBothRolesVersions` قاب دقیقاً ۱ MiB را با هر دو سقف برابر و بودجه‌های دیگر کافی در V1/V2 و هر دو نقش واقعاً می‌پذیرد. |
| ۲۰۵ | `TestPhase2PublicRoleConfigCompilation` کامپایل مثبت انواع مشترک و منفیِ جابه‌جایی ClientConfig/ServerConfig و فیلد Reconnect روی Server را می‌سنجد؛ خطای مورد انتظار ناسازگاری نوع است، نه شکست تصادفی fixture. `TestPhase2PublicReconnectValidationIndependentOfEnabled` و `TestPhase2PublicDisabledReconnectNeverSchedules` اعتبارسنجی پیش از IO و نبود زمان‌بندی/تلاش پس از EOF واقعی با حالت خاموش و زمان‌های حذف‌شده/صریح را می‌سنجند. حالت خاموش از روی پایان Reader/Writer و صفر بودن رزرو/پرچم بازیابی زیر قفل بررسی می‌شود؛ متکی به خوابیدن به اندازهٔ backoff نیست. ارزیابی کامل ساعت/Jitter در فاز ۵ باز است. |
| ۲۰۶ | `TestPhase2PublicSessionDeadlinesIndependentSwappedAndCopied` مقادیر متفاوت و سپس جابه‌جاشدهٔ دو نقش فعال هم‌زمان و کپی آن‌ها را با مشاهدهٔ deadline روی TCP می‌سنجد؛ تنظیمات Session مشترک قابل انتساب و Reconnect مختص Client است. |
| ۲۰۷ | `TestPhase2PublicOwnerBytesAcrossSessionsAndIndependentServer` فقط بودجهٔ بایت Owner را با چند نشست پر می‌کند؛ در مقصد خالی و با ظرفیت تعداد کافی فقط OwnerQueueBytesFull افزایش می‌یابد، Server مستقل می‌پذیرد و پس از آزادسازی ظرفیت پذیرش نخست از سر گرفته می‌شود. |
| ۲۰۸ | `TestPhase2PublicInboundByteValidationBeforeIO` با Session=۸ MiB، Owner=۴ MiB و ۸ MiB−۱ را رد و مساوی و +۱ را پیش از Dial/Listen قبول می‌کند؛ `TestPhase2EqualOwnerByteLimitsDoNotReserveSessionSum` چند Bind واقعی را با سقف‌های برابر و بدون جمع‌رزرو می‌پذیرد. |
| ۲۰۹ | `TestPhase2GenerationChangedBeforeAdmissionBothRoles` هر دو نقش × سه عملیات را پس از انتخاب A معطل و روی B جایگزین می‌کند؛ Request/Async با NotSent و ErrConnectionChanged مستقیم، بدون Callback/بایت روی A یا B و بدون اعتبار در Owner/Handle قدیم/جدید رد می‌شوند؛ فراخوانی تازه روی B موفق است. `TestPhase2AcceptedOperationsNeverMoveToReplacement` پذیرش‌برنده را با Writer معطل می‌سنجد؛ Unknown/یک Completion برای درخواست‌ها، نبود بازپخش و بازگشت بودجه‌ها حفظ می‌شوند. |

دو آزمون رگرسیون مکمل: `TestPhase2RequestTimeoutWhileWriterBlockedKeepsBufferCredit` مستقل‌بودن مهلت درخواست و حفظ حسابداری/نسخهٔ مستقل بافر تا پایان نوشتن را می‌سنجد؛ `TestPhase2StopJoinsDetachedConnectionClose` از بازگشت Stop پیش از Close در حال اجرا جلوگیری و ثبات نتیجهٔ مشترک را بررسی می‌کند.

## اجرا و خروجی واقعی

پیشوند محیط برای فرمان‌های Go: `PATH=/usr/local/go/bin:$PATH GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=2`.

| فرمان | خروجی / log |
| --- | --- |
| `make ci` | exit=0، `Pre-merge gate (make ci): PASS`؛ شامل format/vet، تمام unit/race ریشه، coverage/smoke و golden C++ V1. `make-ci.log` با SHA256 `811f11e0e406572ec92ccbc8daa67496382c708f7d34468da40155c7a462dc2e` |
| `go test -json -count=1 -timeout=180s ./internal/gofirst ./test/phase1 ./test/phase2` | exit=0، **۸۸ تابع اصلی / ۲۸۳ برگ، skip=0**؛ `phase2-normal.log` |
| `go test -json -race -shuffle=20261228 -count=20 -timeout=240s ./internal/gofirst ./test/phase1 ./test/phase2` | exit=0، **۱۷۶۰ / ۵۶۶۰** گذر، skip=0؛ `phase2-race-shuffle.log` با SHA256 `ff07e2fc64755318dd31b10eaf4524cf1337de26a842ef9a997eb5fc55b233a5` |
| `python3 -I -B scripts/ci/test_go_first_phase1.py` | `Ran 5 tests`، `OK`؛ شامل عدم fallback به suite جدید در نبود شیء Git مرجع |
| `go -C examples/cluster test -race -count=1 ./...` | exit=0؛ آزمون واقعی `internal/e2e` موفق، سایر بسته‌های این submodule فاقد تست‌اند |
| `go -C examples/custom-logger test -count=1 ./...` | exit=0، **no test files**؛ فقط ساخت بسته، نه آزمون رفتاری logger |
| `bash scripts/ci/examples-dev-smoke.sh` | exit=0؛ ۱۲ build، تست‌های مثال و ۱۲ جفت loopback شامل خطا، timeout و panic مهارشده توسط Application؛ قطع ناگهانی Server و مشاهدهٔ OnBound دوم پس از restart نیز موفق. `example-dev-smoke.log` |

شکست میانیِ اولین اجرای آزمون جدید Stop ثبت شد: انتظار اجباری `context.Canceled` برای رقابت اتمام عادی/لغو از قرارداد قوی‌تر بود و در حالت Client گاهی nil برمی‌گشت. آزمون اصلاح شد تا هر دو نتیجهٔ مجاز را بپذیرد، اما ممانعت قطعی از انتشار/رویداد و آزادسازی کامل رزروها را حفظ کند. تمام اجراهای نهایی بالا پس از این اصلاح‌اند. شکست مرحلهٔ ساخت در اجرای قدیمی smoke هنگام توسعهٔ موتور، شاهد PASS محسوب نشده است.

## محدودیت‌ها و ادامه

1. `OnInternalError` در API تعریف شده اما مهار/گزارش panic داخلی و صف مستقل گزارش هنوز پیاده‌سازی نشده است. آزمون‌ها و ردیف‌های مربوط در فازهای ۴/۵ باز هستند. README این محدودیت را صریح می‌گوید.
2. آزمون‌های جامع سهمیه‌ها، اولویت Busy، تمام رقابت‌های پاسخ/لغو، حافظهٔ نگه‌داشته‌شده، worker fairness، ساعت/Jitter بازیابی و توقفِ همهٔ مراحل هنوز طبق فازهای ۳ تا ۵ لازم‌اند؛ وجود کد و smoke جای آن‌ها نیست.
3. golden C++ فقط شاهد codec V1 است؛ raw TCP و Go-to-Go به معنی C++ زنده نیستند. هیچ SLA/مبنای کارایی یا qualification صادر نشده است.
4. وضعیت فعلی **uncommitted** است؛ `make ci` باید روی SHA نهایی PR نیز اجرا و ثبت شود. در این نوبت Commit/Push/PR انجام نشد.
5. ادامهٔ برنامه از **۳۰۱، فاز ۳** است؛ طراحی باز نمی‌شود و ردیف‌های بعدی خودکار بسته نمی‌شوند.
