# R5 — ردیابی مراحل تخلیه در تک نشست

۲۰۲۶-۱۲-۲۹، DECISION_LOG §119؛ مبنا `b0562cf242ba97250d2d3bb00f26ae875574cda0` روی `docs/go-first-design-20261223` با تمام کار قبلی محفوظ.

## نتیجه

**محل غالب ماندن اسلات، مسیر برگشت پاسخ تا رسیدن reader مبدأ به header آن پاسخ است؛ اجرای callback یا خود فراخوانی نوشتن عامل غالب این زمان نیست.** در نمونه های موفق measurement با نرخ۱۰۰هزار/ثانیه، میانگین عمر اسلات۵٫۷۱تا۷٫۸۹ms بود؛۹۷٫۸۰تا۹۸٫۳۹٪مجموع این زمان بین انتخاب قاب توسط writer و ورود به پردازش header پاسخ گذشت. تقریباً تمام این فاصله پیش از آغاز حلقهٔ خواندن header همان پاسخ بود؛ خود خواندن و پردازش آن پس از رسیدن نوبتش چند µs طول کشید.

raw استاندارد دو طرف نیز نتیجه را مستقل تأیید کرد: میانگین Offer تا Handler مقصد۱۲۱تا۱۴۶µs، ولی Reply-return مقصد تا Completion مبدأ۵٫۵۷تا۷٫۷۶ms بود. این، زمان خالص شبکه نیست؛ صف/نوبت reader، پردازش قاب های قبلی، kernel/socket و scheduler در مسیر برگشت سهم بالقوه دارند. سهم انحصاری هر یک اثبات نشده است. منبع بعدی بهینه سازی، مسیر خواندن/IO قاب به قاب و تخلیهٔ پاسخ در مبدأ است، نه افزایش کور AsyncSlots یا تغییر ترتیب/عمر callback.

**یک علت دیگر نیز مستقیم ثبت شد:** در trace-both-a، هر۲۲۲ReplyError جدید `ErrCapacity` بود، با `OutboundQueueFrames=256` دقیقاً برابر سقف۲۵۶ و تنها mask ظرفیت=1. هر۲۲۲شناسه در مبدأ Timeout شد. این شاهد علت رخدادهای جدید است؛ نوع خطای ثبت نشدهٔ۶۷شناسهٔ قدیمی بازسازی نشده است.

این نوبت فقط تشخیص است. هیچ fix تولیدی، تغییر API/wire/default/صف/credit/timeout/retry/batching، تنظیم OS، کامیت/پوش/PR/merge/تگ/انتشار انجام نشده است. GF-602/603 کامل OPEN،۱۰Gb/s دومیزبانی BACKLOG،GF-604 HOLD و Performance Gate DISABLED می مانند.

## طرح مشاهده و آزمون

- نسخهٔ اولیه در `artifacts/r5-t1-stage-trace-20261229/` و نسخهٔ دارای مرزهای header در `artifacts/r5-t1-stage-trace-20261229-v2/` هستند. نسخهٔ اولیه، آزمون و smoke آن حذف/بازنویسی نشده اند؛ سنجش اصلی با v2 است.
- overlay پنج فایل runtime/adapter را کپی کرده است؛ هیچ فایل واقعی Go تغییر نکرده است. متن تمام type/layoutهای runtime ثابت است. هیچ pointer یا timestamp به pendingRequest/outgoingFrame/incomingWork افزوده نشده است.
- در هر فرایند یک جدول sequence محدود تا۶۰۰۰۰۰ و۵۱۲رکورد در هر فاز وجود دارد. فقط یک اتصال و پنجرهٔ همین probe پشتیبانی می شود؛ به ماتریس طولانی تعمیم داده نمی شود. رکوردها فقط شناسه/عدد دارند، نه مالکیت اضافهٔ payload یا منابع runtime.
- انتخاب قطعی IDهای مضرب۱۰۲۴ است؛ کنترل کم تراکم مضرب۴۰۹۶. زمان و markerهای منتخب atomic هستند؛ ترتیب اصلی قفل، IO، callback و حسابداری حفظ شده است. header پیش از معلوم شدن ID خوانده می شود؛ برای ثبت مرزهای آن، در حالت trace فعال clockهای سبک Go برای همهٔ headerها خوانده می شوند. پس stride4096 همهٔ سربار مشاهده را چهار برابر کم نمی کند.
- زمان اضافه `time.Since(epoch)` با monotonic همان فرایند است. A و B epoch مستقل دارند؛ هیچ تفریق بین فرایندی یا اختلاط با raw انجام نشده است. audit بین دو طرف فقط از raw معمول با CLOCK_MONOTONIC مشترک و boot ID/time namespace برابر استفاده می کند. هیچ clock.csv/PTP یا RTT/2 ساختگی وجود ندارد.
- حسگر نوع خطای Reply، کپی همان حسگر bounded قبلی است:۴۰۹۶snapshot و۴۰۹۶نوع خطا با شمارندهٔ کامل. زمان Unix آن فقط debug است و وارد محاسبهٔ span نمی شود.

آزمون race هر نسخه موفق بود:۳آزمون اصلی،۲۶زیرآزمون مسیر واقعی و۲۸برگ؛ شامل پذیرش/rollback/بازیابی اعتبار، فرصت Reply و Stop، و آزمون محدودبودن انتخاب/sequence/نوشتن atomic و ثابت ماندن حسابداری. v2 خروجی `ok .../internal/gofirst 1.048s` دارد. هر دو نسخه smoke واقعی با باینری race، نرخ۱۰۰۰،warmup=100ms وmeasurement=200ms داشتند؛ هرکدام۳۰۰درخواست موفق و بدون افت. در smoke v2، برای هر فاز یک نمونه با۴۲marker مبدأ و۲۳marker peer کامل بود و raw کامل reconcile شد. smoke عدد پذیرش کارایی نیست.

## نمونه ها و اجزای زمان

تمام جدول های این بخش فقط نمونه های **موفق و کاملِ measurement** هستند، نه همهٔ درخواست ها یا شکست ها. انتخاب deterministic است و توزیع آماری تصادفی یا اثبات SLA محسوب نمی شود.۲۲۰۳شناسهٔ منتخب مبدأ، دقیقاً با مجموعهٔ IDهای مورد انتظار برابر بودند؛۱۵۴۲پذیرفته و۶۶۱رد شدند. از پذیرفته ها،۲۵۱نمونهٔ warmup و۱۲۹۱نمونهٔ measurement trace موفق کامل دارند. هیچ Timeout به این نمونهٔ انتخاب شده برخورد نکرد؛۳۱۱Timeout کل بار جدا و حذف نشده است. drop/collision/sequence-overflow و marker تکراری در captureها صفر بود.

عمر اسلات از پذیرش تا آزادسازی پس از مصرف است. شش قطعهٔ زیر برای هر نمونه دقیقاً به همین عمر جمع می شوند: پذیرش→writer،writer→response-dispatch،dispatch→result،result→callback،callback و پس از callback→آزادسازی. میانگین قطعه ها قابل جمع است؛ percentileهای جدا جمع نشده اند. زمان write ممکن است با پردازش peer/reader هم پوشان باشد و جداگانه دوباره به مجموع افزوده نشده است.

| capture | N موفق منتخب | عمر اسلات، میانگین µs | پیش از آغاز حلقهٔ header، µs | writer تا response-dispatch، µs | انتظار result تا callback، µs | خود callback، µs |
|---|---:|---:|---:|---:|---:|---:|
| trace-both-a | 340 | 5713.479 | 5579.681 | 5587.609 | 54.940 | 0.604 |
| trace-both-cpu | 311 | 7774.617 | 7640.172 | 7649.787 | 57.022 | 0.712 |
| trace-sparse | 75 | 7891.898 | 7715.309 | 7728.063 | 84.423 | 0.687 |
| trace-source-only | 321 | 7775.615 | 7624.636 | 7633.943 | 58.701 | 0.693 |
| trace-50k | 244 | 1632.909 | 1554.444 | 1573.659 | 19.577 | 0.631 |

ستون پیش از حلقه برابر `max(0, header_loop_enter - writer_selected)` است. اگر reader از قبل منتظر header بوده باشد، این جزء صفر است، نه مقدار منفی یا حذف نمونه. تعداد چنین مواردی در چهار capture صد‌هزار/ثانیه فقط۱مورد در هر capture و در۵۰هزار۲۶مورد بود. خود write در هیچ نمونهٔ موفق بعد از response-dispatch تمام نشد؛ این یک مشاهده است، نه فرض همیشگی ترتیب IO.

در نرخ۱۰۰هزار، میانگین پذیرش→writer حدود۵۸تا۷۱µs، خود write حدود۷٫۵تا۸٫۴µs، response-dispatch→result حدود۵٫۹تا۷٫۶µs و بعد از callback→آزادسازی حدود۲٫۸تا۳٫۵µs بود. انتظارهای منفرد entry/owner در نقاط مشاهده شده µs یا کمتر بودند؛ یک قفل منفرد با انتظار ms علت غالب نمونه ها نبود. انتظار در صف/چرخهٔ reader و هزینهٔ تجمعی تکرار قفل/IO هنوز ممکن است مهم باشد. این با گفتن «هیچ هزینهٔ قفلی نداریم» فرق دارد.

مرزهای header جدا ثبت شدند: ورود حلقه، آغاز/پایان خواندن بایت اول، تنظیم deadline، بقیهٔ header، parse، خروج wrapper IO، قفل entry/owner برای lastActivity و dispatch. برای زمان وابسته به درخواست، بازه ها به `writer_selected` clip می شوند؛ خواندن بایت اول ممکن است پیش از ارسال آن درخواست شروع شده و حتی idle بین فازها را در خود داشته باشد. بازهٔ بدون clip، «تأخیر همان درخواست» نامیده نشده است. در نمونه های صد‌هزار، خواندن بایت اول پس از این clip میانگین۲٫۵تا۶٫۲µs و انتظار owner برای lastActivity حدود۰٫۱µs بود؛ زمان بزرگ پیش از ورود به حلقهٔ مربوط به آن header قرار دارد.

### شاهد مستقل raw و peer

raw macroها از همان IDهای موفق استفاده می کنند؛ clock domain و هویت مشترک برای این audit تأیید شده است. این ها مرزهای ابزارند، نه زمان خالص کابل/شبکه.

| capture | Offer→Handler، میانگین µs | Handler→Reply-return، µs | Reply-return→Completion، µs |
|---|---:|---:|---:|
| trace-both-a | 145.587 | 2.622 | 5573.354 |
| trace-both-cpu | 121.082 | 2.654 | 7661.307 |
| trace-sparse | 140.167 | 2.890 | 7758.016 |
| trace-source-only | 129.973 | 2.208 | 7652.969 |
| trace-50k | 251.113 | 2.673 | 1388.021 |

در traceهای دوطرفهٔ صد‌هزار، زمان محلی peer از ورود readRequest **پس از header** تا پایان write، میانگین۳۸٫۵تا۵۰٫۶µs بود؛ صف ورودی تا Handler حدود۱۴تا۲۰µs و خود Handler حدود۳µs. زمان انتظار دریافت header در peer جزو این span محلی نیست؛ raw Offer→Handler آن مرز بزرگ تر را کنترل می کند. این اعداد با محل غالب تأخیر در مسیر برگشت/reader مبدأ سازگارند، ولی تفکیک scheduler از kernel/socket یا هزینهٔ تک تک قاب های قبلی را اثبات نمی کنند.

در۵۰هزار، رفتار یکنواخت نیست: میانگین عمر اسلات۱٫۶۳ms،اما P90 حدود۶٫۸۳ms است؛ raw Offer→Completion نیز median≈۱۰۹µs وP90≈۶٫۸۴ms داشت. میانگین های جدول را تأخیر ثابت هر پیام ننامیم.

## خطای Reply: این بار علت ثبت شد

در trace-both-a،۲۲۲ReturnSample و۲۲۲CapacitySample کامل و بدون truncation داریم:

- کلاس همه `capacity`، متن `neta: capacity exhausted`؛ تمام موارد measurement هستند.
- در همهٔ snapshotها، `SessionFrames=SessionFrameLimit=256` و `Mask=1`؛ سقف owner/بایت/ApplicationBytes علت هم زمان نبود.
- هر نمونه با connection/sequence در همان peer و ID/session/phase/direction با raw دو طرف تطبیق یافت: یک Handler،یک ReplyError و یک Timeout مبدأ. هیچ retry وجود ندارد.
- در [respond](../../../internal/gofirst/message_output.go:245)، این خطا پیش از encode/enqueue قاب برمی گردد و فرصت پاسخ مصرف نمی شود. echo ابزار فقط یک تلاش دارد؛ پاسخ ارسال نشده و درخواست پذیرفته شده در مبدأ سرانجام timeout می شود.

این زنجیرهٔ علت، برای۲۲۲رخداد جدید مستقیم ثبت شده است. نوع خطای۶۷رخداد تاریخیِ فاقد این داده قطعی اعلام نشده است. در native-off نیز۶۵Busy و۸۹Timeout بدون Handler ثبت شدند، اما ReplyError صفر بود؛ این یک کلاس جداست. حتی اگر شمار BusyDropped با۸۹برابر باشد، از برابری شمارنده هویت تک تک آن رخدادها اثبات نمی شود.

## کنترل ها و سلامت کل بار

همهٔ mainها T/۱،payload۱۰۲۴،Async،GOMAXPROCS=6 برای هر فرایند،warmup۱s،measurement۵s،drain≤۳۵s،timeout پیش فرض۳۰s،spin-window=100us و loopback هستند. فقط۵۰هزار نرخ کمتر دارد. دو CLI،native با trace خاموش،دوطرفه،CPU،stride4096 وsource-only جدا گزارش شده اند. هیچ تحلیل سنگین هم زمان با بار نبود.

| capture | موفق measurement | رد مستقیم | Busy | Timeout | P99 تزریق، کران بالای µs |
|---|---:|---:|---:|---:|---:|
| control-before | 308164 | 191836 | 0 | 0 | 949.6 |
| native-off | 342671 | 157175 | 65 | 89 | 904.7 |
| trace-both-a | 351691 | 148087 | 0 | 222 | 726.5 |
| trace-both-cpu | 322159 | 177841 | 0 | 0 | 1284.4 |
| trace-sparse | 322612 | 177388 | 0 | 0 | 838.2 |
| trace-source-only | 321603 | 178397 | 0 | 0 | 1024.2 |
| trace-50k | 247051 | 2949 | 0 | 0 | 87.6 |
| control-after | 324761 | 175239 | 0 | 0 | 704.8 |

همهٔ mainها verdict=`REJECT_HEALTH` دارند. فقط شرط تزریقِ بار۵۰هزار `PASS_OBSERVED_LOCAL_RUN` است و آن هم۲۹۴۹رد دارد؛ قبولی بار یا R5 نیست. خروجی P99 از histogram۱۰۰ns است، نه quantile دقیق. native-off،trace-both-a،sparse وcontrol-after به ترتیب۸/۳/۶/۵عرضه بعد از مرز measurement دارند؛ داده و slip محفوظ اند.

مجموع measurement:۳۷۵۰۰۰۰عرضه =۲۵۴۰۷۱۲موفق +۱۲۰۸۹۱۲رد مستقیم +۶۵Busy +۳۱۱Timeout. مجموع warmup:۷۵۰۰۰۰عرضه =۴۶۳۲۷۰موفق +۲۸۶۷۳۰رد مستقیم؛ Busy/Timeout گرم کردن صفر است. ردهای warmup به ترتیب جدول۲۰۴۷۸،۴۴۴۲۶،۴۲۷۱۰،۴۵۶۱۱،۵۰۱۰۹،۳۲۳۵۶،۳۹۰۴،۴۷۱۳۶هستند. wrong/duplicate/internal-error/mismatch صفر و تمام درخواست ها نتیجه دارند. در measurement هشت close عمدی و هشت گزارش با نیت نامعلوم ثبت شد؛ `unexpected_disconnects=0` این ابهام را حذف نمی کند.

تفاوت موفقیت CLI و native، یا strideهای مختلف، درصد قطعی سربار یا بهبود نیست؛ میزبان مشترک و زمان اجراها متفاوت است. traceهای sparse وsource-only همان محل غالب را نشان دادند، اما یک counterfactual دقیق و هم زمان با نسخهٔ عادی نیستند. هیچ source تولیدی بهینه نشده تا before/after اصلاح ادعا شود.

## CPU و جهت ادامه

خروجی CPU دو طرف بدون pruning (`-nodecount=0 -nodefraction=0 -edgefraction=0`) نگه داشته شد. در مبدأ۱۴٫۰۱s نمونه: syscall سطح پایین۶٫۸۷s/۴۹٫۰۴٪ flat، `writeMessages`۳٫۹۳s/۲۸٫۰۵٪ cum، `readMessages`۲٫۸۲s/۲۰٫۱۳٪ cum، `Mutex.Lock`۱٫۳۰s/۹٫۲۸٪ cum و `sharedClock.readNS` ابزار۳٫۳۳s/۲۳٫۷۷٪ cum بود. در peer۸٫۲۵s نمونه،readMessages۳٫۳۰s/۴۰٪ وinternalIO۳٫۶۱s/۴۳٫۷۶٪ cum بود. stackها هم پوشان اند؛ درصدهای تجمعی جمع نمی شوند و CPU، زمان دیواری یا delay قفل نیست.

سربار حسگر صفر نیست: `r5Now` در پروفایل مبدأ۰٫۱۳s/۰٫۹۳٪ وpeer۰٫۰۷s/۰٫۸۵٪ cum نمونه داشت. نبود نمونه برای helper دیگر، صفر هزینه بودن را ثابت نمی کند. ساعت عادی R5 نیز هزینه دارد؛ این مطالعه آن را علت انحصاری نمی نامد.

[reader فعلی](../../../internal/gofirst/message_reader.go:27) برای بایت اول،بقیهٔ header وبدنه خواندن های جدا،deadline و چند عبور entry/owner/internalIO دارد. همراه backlog پیش از header و پاسخ سریع peer، این مسیر نامزد نخستِ بهینه سازی کنترل شده است. buffered/batched IO یا کاهش عبور تکراری باید بعداً با تصمیم مستقل و حفظ bounded memory،اولویت control/Busy،deadline،SendState،عمر بافر/credit وD-041 بررسی شود. این گزارش چنین fixی را اعمال یا از پیش قبول نکرده است؛ افزایش AsyncSlots یا آزادسازی قبل از پایان callback، جای حل گلوگاه نیست.

## شواهد، فرمان و حدود انتقال

۲۵۴ورودی Go/Python/build با قبل برابرند؛ اثرانگشت snapshot تأییدشده `9533ea67f7603953dfea97d26b4219a500b52719dfad3decba1e6ab07efe9361`. make ci کامل دوباره اجرا نشد، چون محصول تغییر نکرده است. main۱۶فرایند وsmoke v2 دو فرایند همگیexit=0؛ در این۹capture،۱۸۰۱۴۲۸۴رخداد attempted=recorded،افت/write-error صفر و۱۱۵۳۶۴۳۹۹۲بایت events/ready/resources داریم. ledger۱۷۱فایل را ثبت و تمام digestهای نهایی دوباره کنترل شدند. نسخهٔ اولیه وsmoke آن جدا محفوظ وraw آن نیز reconcile شده است؛ در شمار main/v2 ادغام نشده است.

| شاهد v2 | SHA-256 |
|---|---|
| CLI کنترل | `a673adac9819bc82a861cf1e5a945a815f14b29dee4901c6a2b80e61b1e25e45` |
| r5-stage.test | `46be05e995540bcf4adf81e0ad83926ac3f543073281117e15b13c62ad2de181` |
| r5-stage-race.test | `545ab61b2bf0a989c5e8388fc8e6042dba80842a87edab0db0b305dceabbcbe7` |
| overlay.json | `775d4f4f1d507594947411d0aae781d8c4f7fccfe883887e8c925146755df9c0` |
| instrumentation.patch | `b68e162e4002db8755700e5d0bed049d8d0297979d613ae19fe30c4a88708ad0` |
| overlay-tests.log | `0bcca57dd990e8aae879384333757189a1d6694b5911f7be906e4da535e3a40d` |
| result.json | `435452d5fbee918c716cec75fcc016b1eed3f2fb39c5e26f68d3d008dd69eec0` |
| analysis.json | `200047834aa768d2e9f0cb1e1826b1fb194c1b6596438bb22d776308d0905467` |
| raw-gap-audit.json | `6ec9f98de7f8698826f2c2a26beb6c208a77de779291cbdb261cf9f54b24bc5c` |
| selection-coverage.json | `0386799f757c91cfca328d731063419a38107917b7e752080d8e96f1ac6d6fce` |
| verification.json | `eb8277c2dc90be42a6607e8dbcc125c408cd249fa7d29ea75fa7d003c4a83a88` |

پیش پرواز main:۲۳۸۷۲۰۳۸۰۹۲۸بایت داده و۱۳۱۶۳۸۴۷۶۸۰۰بایت scratch آزاد؛ بودجهٔ این بار کوتاه۱٫۶GB raw +۱۰GiB ذخیره بود، نه ظرفیت ماتریس/دوام کامل. Go1.27.4،میزبان مشترک Linux؛ تاریخ UTC captureها روز۲۸دسامبر و تاریخ محلی گزارش۲۹دسامبر است. هیچ برنامهٔ دیگران متوقف یا OS تنظیم نشده است.

محیط ساخت: `PATH=/usr/local/go/bin:$PATH GOCACHE=/tmp/neta-go-gocache GOWORK=off GOPROXY=off GOTOOLCHAIN=local`؛ فرمان ها از ریشهٔ مخزن و با همین محیط اجرا شدند. این ها سابقه اند، نه مجوز بازنویسی outputهای موجود؛ برای تکرار،پوشه/run-id/output تازه وpreflight تازه لازم است.

```bash
python3 -I -B artifacts/r5-t1-stage-trace-20261229-v2/prepare_overlay.py
```

```bash
GOMAXPROCS=2 NETA_R5_STAGE_TRACE=1 go test -race -v -overlay artifacts/r5-t1-stage-trace-20261229-v2/overlay.json -run '^TestR5Stage|^TestR5ReplyDiagnosticCapture$' -count=1 -timeout=90s ./internal/gofirst
```

```bash
GOMAXPROCS=6 go build -trimpath -o artifacts/r5-t1-stage-trace-20261229-v2/r5-control ./cmd/r5
```

```bash
GOMAXPROCS=6 go test -c -overlay artifacts/r5-t1-stage-trace-20261229-v2/overlay.json -o artifacts/r5-t1-stage-trace-20261229-v2/r5-stage.test ./cmd/r5
```

```bash
GOMAXPROCS=2 go test -c -race -overlay artifacts/r5-t1-stage-trace-20261229-v2/overlay.json -o artifacts/r5-t1-stage-trace-20261229-v2/r5-stage-race.test ./cmd/r5
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-t1-stage-trace-20261229-v2/capture.py smoke
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-t1-stage-trace-20261229-v2/analyze.py smoke
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-t1-stage-trace-20261229-v2/capture.py
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-t1-stage-trace-20261229-v2/analyze.py
```

```bash
python3 -I -B artifacts/r5-t1-stage-trace-20261229-v2/raw_gap_audit.py
```

```bash
python3 -I -B artifacts/r5-t1-stage-trace-20261229-v2/verify.py
```

native wrapper با `-test.run=^TestStageTraceRun$ -test.count=1 -test.timeout=90s` وJSON آرگومان های CLI در `NETA_R5_DIAGNOSTIC_ARGS` اجرا شد؛ `NETA_R5_STAGE_OUT` مسیر O_EXCL،`NETA_R5_STAGE_TRACE=0/1` و`NETA_R5_STAGE_STRIDE=1024/4096` انتخاب trace هستند. فقط trace-both-cpu،`-test.cpuprofile=...-{A,B}.cpu` دارد. فرمان دقیق وپورت هر نقش در result.json وdriver محفوظ است؛ driver فقط child خودش را terminate وjoin می کند. rawهای main وsmoke v2 در `artifacts/r5-t1-stages-v2-{label}-20261229-{A,B}` هستند.

هر۹جفت v2 با `scripts/qualification/r5_reconcile.py --a <A> --b <B> --output <fresh.json> --same-host-monotonic` تطبیق و acquisition تأیید شدند؛ این با verdict سلامت متفاوت است. raw/overlay/helper/binaryها ignored و محلی اند و با Git منتقل نشده اند. روی میزبان فاقد آن بسته باید حسگر طبق شرح فوق دوباره ساخته،آزمون وhash نسخهٔ تازه ثبت شود. گزارش های قبلی [پذیرش](NETA_GO_R5_ADMISSION_DIAGNOSIS_2026-12-29.md) و[Reply](NETA_GO_R5_T1_REPLY_DIAGNOSIS_2026-12-29.md) محفوظ اند و نتایج تاریخی با دادهٔ تازه جایگزین نشده اند.

کنترل پایان ثبت:۱۸ردیف جدول های مرحله/raw/سلامت با JSON شواهد،هر۸کران P99 با quantile دقیق raw (اختلاف کمتر از۱۰۰ns)،hashهای جدول با فایل ها و۳۶۸پیوند نسبی گزارش وچهار سند زنده تطبیق یافتند. همهٔ۱۷۱digest دفتر نهایی و۲۵۴ورودی محصول مستقلاً دوباره برابر بودند؛ `git diff --check` موفق است. این کنترل مستندات، آزمون CI تازه یا تغییر verdict بار نیست.
