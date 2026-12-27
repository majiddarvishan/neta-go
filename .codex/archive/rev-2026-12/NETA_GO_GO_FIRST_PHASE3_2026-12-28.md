# Go-first — فاز ۳، ظرفیت و انتقال (۳۰۱ تا ۳۰۷)

تاریخ ثبت: ۲۰۲۶-۱۲-۲۸. مجوز اجرا: `.codex/DECISION_LOG.md` §105 و تصمیم‌های مصوب D-001 تا D-079؛ این کار بازگشایی طراحی نیست.

## وضعیت و شناسنامهٔ شواهد

**IN_PROGRESS / WIP — ثبت نهایی شواهد هنوز آغاز نشده است.** پس از وقفه، ابزار Bash چند بار پیش از اجرای فرمان به علت timeout سرویس بررسی مجوز در Auto Mode متوقف شد. در نوبت درخواست ثبت/پوش، ابزار دوباره در دسترس شد و یک بررسی کوتاه موفق بود؛ اما manifest نهایی همچنان وجود ندارد و دروازهٔ کامل اجرا نشده است. **ردیف‌های ۳۰۱ تا ۳۰۷ باز می‌مانند.** ذخیرهٔ WIP به معنی پایان فاز سوم یا شاهد PASS کامل نیست.

- HEAD آغاز کار: `3d88fe9febbaba0e399e64d96c6ec8d75c21a177`، شاخهٔ `docs/go-first-design-20261223`، پاک و همگام با origin.
- مرجع: `v1.3.0` در `4ac9974e6a55fb84804657ee181d6f4ab324aa2f`؛ تگ‌ها تغییرناپذیرند.
- بررسی کوتاهِ پیش از ذخیره روی HEAD آغاز کار + فایل‌های Go تغییرکرده/جدید انجام شد، نه SHA نهایی یک PR. صاحب پروژه بعداً دستور ثبت و پوش اطلاعات ادامه را دادند؛ این گزارش پیش از اجرای کامیت/پوش ذخیره نوشته شده و SHA/نتیجهٔ آن از Git قابل بررسی است. PR یا انتشار مجاز/انجام نشده است.
- مقصد برنامه‌ریزی‌شدهٔ شواهد نهایی: `artifacts/go-first-phase3-20261228-verified/manifest.json` و logهای کنار آن؛ manifest هنوز ساخته نشده است. این خروجی‌ها ignored و محلی‌اند.
- ابزار ثبت محلی: `artifacts/go-first-phase3-20261228/capture.py`؛ فهرست ورودی‌های tracked و untracked غیرignored شامل Go، go.mod/go.sum، Makefile، scripts/ci و testdata با SHA256 ثبت و در پایان اجرا دوباره مقایسه می‌شود. مستندات بعد از اجرا در اثرانگشت ساخت نیستند.
- Performance Gate **DISABLED**؛ کارایی/R5 **NOT_RUN**؛ C++ زنده **NOT_CHECKED**. هیچ SLA، مبنای عملکرد یا آمادگی انتشار نتیجه نمی‌شود.

## بررسی کوتاه پیش از ذخیرهٔ WIP

فرمان واقعی با خروجی موفق:

```bash
PATH=/usr/local/go/bin:$PATH GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=2 go test -race -count=1 -timeout=120s ./internal/gofirst -run '^TestPhase3'
```

```text
ok   github.com/majiddarvishan/neta-go/internal/gofirst 5.155s
```

- HEAD پایه: `3d88fe9febbaba0e399e64d96c6ec8d75c21a177`؛ فقط ۱۱ فایل Go تغییرکرده/جدید این گام نسبت به آن پایه، با اثرانگشت `65a130860e6c7a85967664e13bdee8dde50e80e33a283031736306e4786a9b4e`.
- روش اثرانگشت: نگاشت مسیر نسبی هر فایل Go تغییرکرده/جدید به SHA256 بایت‌های آن، سپس SHA256 از JSON با `sort_keys=True` و `separators=(',', ':')`. این اثرانگشت فقط Goهای این گام است، **نه manifest تمام ورودی‌های دروازهٔ نهایی**.
- log محلی: `artifacts/go-first-phase3-20261228-save-check.log`؛ SHA256=`774cb1067546574df15aa5358a60673ada5abacd9bdd521b55709e445f2ea25e`.
- `git diff --check` موفق و نبود تغییر در `internal/core`، `internal/wire`، `neta.go` و `internal/gofirst/settings.go` بررسی شد.
- این بررسی جای race/shuffle بیست‌باره، make ci، نمونه‌های عمومی و شمارش بدون skip در ثبت نهایی را نمی‌گیرد.

## تغییر کد در محدودهٔ مصوب

1. `internal/gofirst/busy_queue.go`: صف Busy به حلقهٔ محدود با رشد برحسب نیاز و سقف تنظیمات تبدیل شد. هر ورودی فقط Sequence است؛ قاب bodyless هنگام انتخاب Writer ساخته می‌شود. برداشت، جایگاه را صفر می‌کند و حافظه با تاریخچهٔ ترافیک رشد نمی‌کند.
2. `message_output.go`: رزرو Busy همچنان مستقل از خروجی عادی و در هر دو سطح است؛ جایگاه queued و in-flight تا پایان نوشتن حساب می‌شود. شمارش BusyBurst در سقف مصوب اشباع می‌شود تا جریان طولانیِ فقط Busy به سرریز شمارنده نرسد. فقط انتخاب قاب عادی آن را صفر می‌کند؛ Enquire شمارش را تغییر نمی‌دهد.
3. `message_state.go`: قطع، اعتبار Busyهای هنوز در حلقه را پس می‌دهد؛ اعتبار قاب in-flight فقط با پایان Writer آزاد می‌شود. ساختار صف عادی، API، wire و پیش‌فرض‌ها تغییر نکردند.
4. آزمون‌های کنترل‌شده به فایل‌های `phase3_*_test.go` در `internal/gofirst` اضافه شدند. از سازنده‌ها/عملیات عمومی، Bind واقعی، net.Pipe، TCP محلی، سدهای کانالی و مشاهدهٔ Stats/Write/Read استفاده می‌کنند. انتظار زمانی فقط برای مهلت واقعی انتقال است؛ ترتیب کارها با Sleep حدس زده نمی‌شود.

`internal/core`، `internal/wire`، root facade، تنظیمات عمومی و fixture C++ در این گام تغییر نمی‌کنند. API قدیمی یا shim اضافه نشده است.

## نگاشت معیارهای پذیرش

این جدول محل بررسی هر معیار را نشان می‌دهد؛ نتیجهٔ نهایی فقط با اجرای ثبت‌شدهٔ بخش بعد معتبر است.

| ردیف | آزمون و دامنهٔ مشاهده |
| --- | --- |
| ۳۰۱ | `TestPhase3OutboundLimitsAndQueuedCancellation`: هر دو نقش × Session/Owner × تعداد خروجی، بایت صف و ApplicationBytes؛ رد فوری Sync/Async/OneWay بدون رزرو ناقص، لغو queued با NotSent، حفظ بافر Writer و بازیابی پذیرش. `TestPhase3OwnerOutboundBudgetAcrossSessions`: سقف کل با دو نشست واقعی TCP، در حالی که هر نشست هنوز ظرفیت دارد. `TestPhase3PendingAsyncAndResponseCapacityRollback`: رزرو Pending/Async/ResponseBytes در دو سطح و دو نقش، rollback و استقلال OneWay. `TestPhase3IncompleteInboundFrameReturnsBothCredits`: EOF و مهلت assembly در دو نقش، بدون تحویل قاب ناقص و با بازگشت اعتبار بدنه. `TestPhase3InboundBufferChargedUntilCallbackReturn`: خروج از صف و Close اعتبار بافر Callback در حال اجرا را زود آزاد نمی‌کنند. آزمون‌های خطای نوشتن ردیف ۳۰۴ نیز بازگشت اعتبار queued/in-flight را بررسی می‌کنند. `TestPhase3BusyCloseReturnsQueuedAndInflightCredits` قطع هم‌زمان با Busy جاری/صف‌شده، آزادسازی یک‌باره، سقف بایت کنترل Session/Owner و بازیابی سهمیه روی نسل تازه را بررسی می‌کند. |
| ۳۰۲ | `TestPhase3InboundFrameSaturation`: اشباع مستقل تعداد Session و Owner با فضای بایتی کافی، همان Sequence/bodyless Busy، کنترل و بازیابی. `TestPhase3InboundBusyQuotaIsolation`: سهمیه‌های مستقل Session/Owner، عادیِ پر، Busy queued/in-flight، حذف بدون Busy معوق، حفظ اتصال و بازگشت سهمیه. آمار علت رد با BusySent/BusyDropped و آمار نشست‌های دیگر مخلوط نمی‌شود. `TestPhase3InboundSimultaneousLimitsSingleCause`: در پر بودن هم‌زمان دو سطح فقط یک علت ثابت ثبت می‌شود. |
| ۳۰۳ | `TestPhase3WriterPriorityBusyBurstAndUnbind`: قاب جاری قطع نمی‌شود، Enquire در اولین انتخاب بعدی مقدم است؛ با N=2 پس از دو Busy یک قاب عادی FIFO می‌آید، کنترل‌های میان Busy شمارش را صفر نمی‌کنند؛ پس از خالی شدن عادی، چهار Busy متوالی (بیش از N) پیش می‌روند. Reply پذیرفته‌شده پیش از Unbind نوشته می‌شود. `TestPhase3UnbindDrainsAcceptedOutputAndRejectsNew`: در شروع Unbind، چند خروجی قبلی هنوز در صف‌اند؛ درخواست/OneWay جدید رد و خروجی‌های پیشین به‌ترتیب قبل از Unbind نوشته می‌شوند. `TestPhase3BusyRingBoundedReuse`: wrap/growth و بازاستفادهٔ حلقه در سقف‌های ۱، ۳، ۷ و ۶۴. |
| ۳۰۴ | `TestPhase3WriteFailureClosesAndSettlesOnce`: خطا/timeout × صفر‌بایت/قاب ناقص × Sync/Async؛ قطع نشست و عدم آغاز قاب بعدی، یک نتیجه، Writing=Unknown و Queued=NotSent. `TestPhase3QueuedTimeIsNotFrameWriteTimeout`: ماندن در صف از مهلت نوشتن قاب دوم کم نمی‌کند. `TestPhase3ProgressCannotExtendFrameWriteTimeout`: دو پیشرفت جزئی واقعی deadline مطلق را تمدید نمی‌کنند. `TestPhase3RequestEndDoesNotCutCurrentWrite`: لغو/مهلت درخواست در Sync/Async قاب جاری را نیمه‌کاره قطع نمی‌کند؛ کپی، اعتبار تا پایان استفاده، پاسخ دیررس و نتیجهٔ یکتا حفظ می‌شوند. `TestPhase3RequestTimeoutThenWriteFailureHasOneResult`: پس از نتیجهٔ ErrRequestTimeout، خطای نوشتنِ بعدی نشست را می‌بندد، اما نتیجهٔ دوم تولید نمی‌کند. |
| ۳۰۵ | `TestPhase3OneWayAdmissionNoResponseTrackingOrReplay`: پذیرش پیش از آزادسازی Writer، بدون Pending/ResponseBytes/AsyncSlots/مهلت درخواست؛ خطای دیرهنگام فقط رخداد اتصال و عدم بازپخش روی جایگزین دستی. `TestPhase3OneWayCopiesUntilWriteEnds`: کپی پیش از بازگشت و حفظ حسابداری تا پایان Write. `TestPhase3OneWayNoReplayOnAutomaticRecovery`: EOF واقعی با Reconnect فعال، Bind نسل تازه از supervisor واقعی (نه Connect دستی)، بدون بازپخش پیام Writing یا Queued؛ فقط پیام تازه و سپس پاسخ Enquire روی نسل جدید مشاهده می‌شوند. |
| ۳۰۶ | `TestPhase3InboundByteSaturationBoundedDiscardAndBoundary`: Session/Owner × V1/V2 × ارسال/حذف Busy، با تعداد کافی؛ فقط شمارندهٔ بایت همان سطح تغییر می‌کند. بدنهٔ ردشده در قطعه‌های نامنظم کنار گذاشته می‌شود و بافر ارائه‌شده به Read حداکثر ۴۰۹۶ است؛ یک پاسخ واقعی Pending بلافاصله پس از بدنه به‌درستی تطبیق می‌یابد. قاب در مرز دقیق فضای آزاد پذیرفته و پس از تخلیه، قاب ۱ MiB پذیرفته می‌شود. |
| ۳۰۷ | `TestPhase3InboundBusyAgreementPerPeerAndReconnect`: روی یک Server همتای صریح/نامعلوم هم‌نسخه و سپس تخصیص معکوس توافق، در V1/V2 و اشباع تعداد/بایت؛ فقط همتای نامعلوم بدون Busy بسته می‌شود و دیگری/نشست پُرکننده سالم می‌مانند. سهمیهٔ پر روی همتای دارای توافق فقط حذف/BusyDropped دارد. هر دو نام پس از اتصال تازه همان سیاست و Stats مستقل همان نسل را دارند. `TestPhase3InboundClientBusyAgreement`: سمت Client با/بدون BusyAgreed و V1/V2 نیز مستقل بررسی می‌شود؛ هیچ قاب ردشده به OnRequest نمی‌رسد. |

## فرمان‌های ثبت نهایی

محیط: `PATH=/usr/local/go/bin:$PATH GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=2`.

- `go test -json -count=1 -timeout=180s ./internal/gofirst -run=^TestPhase3`
- `go test -json -race -shuffle=20261228 -count=20 -timeout=300s ./internal/gofirst ./test/phase1 ./test/phase2`
- `make ci` — format/vet، تمام unit/race ریشه، coverage/smoke و golden C++ V1.
- `python3 -I -B scripts/ci/test_go_first_phase1.py`
- `go -C examples/cluster test -race -count=1 ./...`
- `go -C examples/custom-logger test -count=1 ./...` — بسته فاقد test است؛ این فرمان فقط build را تأیید می‌کند.
- `bash scripts/ci/examples-dev-smoke.sh` — نمونه‌های واقعی loopback و restart/reconnect.

## نقطهٔ ادامه بدون وابستگی به این جلسه

1. شاخه و وضعیت Git را بررسی کنید؛ کامیت ذخیرهٔ WIP را با پایان فاز اشتباه نگیرید. مرجع و تگ‌ها محفوظ‌اند. هیچ تغییر خارج از کار خودتان را reset/restore/clean نکنید.
2. اگر اسکریپت محلی `artifacts/go-first-phase3-20261228/capture.py` موجود است، ابتدا آن را بخوانید؛ اجرای آن باید از ریشهٔ مخزن باشد. مقصد را با `mkdir()` بدون `exist_ok` می‌سازد. اگر پوشهٔ مقصد از قبل وجود دارد، محتوای آن را بررسی و حفظ کرده، برای اجرای تازه مسیر تازه انتخاب کنید؛ شواهد قبلی را بازنویسی نکنید.
3. فایل‌های artifacts به Git اضافه یا پوش نمی‌شوند. در clone تازه، نبود این اسکریپت/خروجی‌ها طبیعی است. تمام فرمان‌های لازم در بخش قبل هستند و می‌توان آن‌ها را با ثبت خروجی در پوشهٔ تازه اجرا کرد؛ ادامه به وجود اسکریپت محلی وابسته نیست.
4. پیش از اجرا برای تمام ورودی‌های tracked و untracked غیرignored شامل Go، go.mod/go.sum، Makefile، scripts/ci و testdata نگاشت SHA256 بسازید؛ HEAD دقیق، شاخه، Go version، محیط و زمان UTC را ثبت کنید. برای هر فرمان متن دقیق، exit code، زمان و SHA256 log را در manifest بگذارید. فایل‌های JSON آزمون‌ها باید گذر همهٔ آزمون‌های مورد انتظار و صفر skip را نشان دهند؛ یک exit code بدون شمارش کافی نیست.
5. پس از اجرای همهٔ فرمان‌ها، ثابت‌ماندن تمام ورودی‌های ثبت‌شده و حفظ موتور مرجع/codec را بررسی کنید. اگر ورودی‌ها تغییر کردند، اجرا شاهد نسخهٔ جدید نیست. فقط با شواهد کامل می‌توان وضعیت ۳۰۱ تا ۳۰۷ را در TASKS، HANDOFF و برنامهٔ اجرا تغییر داد. مراحل بعدی خودکار بسته نمی‌شوند.
6. Go در `/usr/local/go/bin` است؛ محیط آفلاین بخش قبل را حفظ کنید. برای توسعه وابستگی تازه، تغییر API/default/wire یا اجرای سنگین مجوز تازه لازم است. مهار panic داخلی و OnInternalError همچنان پیاده‌سازی نشده و در فازهای بعد بازند.

## شکست‌های میانی و حدود روش

- اجرای میانی در حالی که تست Writer هنوز در حال توسعه بود، به دلیل استفادهٔ نادرست harness از WaitCallbacks پیش از shutdown و انتظار خروج فوری Worker زنده شکست خورد/timeout شد. اصلاح در تست بود؛ باگ runtime تأیید نشد.
- تکرار آزمون قاب ورودی ناقص نشان داد نوشتن موفق TCP یا کانال تغییر داخلی به‌تنهایی سدِ «رزرو پیش از خواندن بدنه» نیست. تست با مشاهدهٔ آغاز Read بدنه، پس از رزرو واقعی، ترتیب‌بندی شد؛ assertion آزادسازی اعتبار حذف یا ضعیف نشد.
- سه ثبت مقدماتی برای تکمیل معیارهای صریح باقی‌ماندهٔ Unbind، Busy-only، timeout-then-write-error و اعتبار Busy هنگام Close متوقف شدند. فقط پوشهٔ `go-first-phase3-20261228-verified` پس از ثبات همهٔ فایل‌ها می‌تواند مبنای حکم نهایی باشد؛ خروجی‌های ناقص/متوقف‌شده شاهد PASS نیستند.
- bounded-buffer assertion اندازهٔ بافر ارائه‌شده به Read را می‌سنجد؛ ادعای اندازه‌گیری کل heap یا retained-memory نیست. net.Pipe و TCP loopback شاهد محلی‌اند، نه اندازه‌گیری روی دو میزبان یا C++ زنده.
- قراردادهای جامع نتیجه، حافظه، Workerها، panic داخلی/OnInternalError، تمام سیاست‌های بازیابی و Stop همچنان در فازهای ۴/۵ هستند. بستن فاز ۳ نباید آن ردیف‌ها را خودکار ببندد.
