# R5 — اصلاح محدود reader/IO و شواهد قبل و بعد

۲۰۲۶-۱۲-۲۹، DECISION_LOG §120؛ دستور صاحب پروژه: «اصلاح مسیر IO». مبنا `b0562cf242ba97250d2d3bb00f26ae875574cda0` روی `docs/go-first-design-20261223` با تمام مستندات کامیت نشدهٔ پیشین محفوظ.

## نتیجه و حد پذیرش

**اصلاح خصوصی reader و حفظ قراردادهایش با شواهد محلی کامل شد؛ R5 کامل یا سلامت بار هدف پذیرفته نشده است.** در دو مقایسهٔ T/۱ بدون پروفایل، تعداد موفق های measurement از ۲۹۷۰۰۱/۳۳۵۹۷۴ به ۴۸۷۲۵۰/۴۹۶۸۳۶ از ۵۰۰۰۰۰ عرضه رسید. میانگین raw Reply-return تا Completion در موفق ها از ۷٫۳۸ تا ۸٫۳۹ ms به ۰٫۲۳۵ تا ۰٫۲۴۵ ms کاهش یافت. بهبود در ۵۰ هزار و P/M نیز دیده شد؛ این نتیجهٔ همین probe های کوتاه و میزبان مشترک است، نه ظرفیت پایدار یا baseline عددی مصوب.

**شکست ها باقی اند و بعضی در شکل دیگری ظاهر شدند:** دو T/۱ پس از اصلاح هنوز ۱۵۶۴۴ رد مستقیم و ۲۷۰ Timeout داشتند؛ در همین دو measurement قبل، ۳۶۷۰۲۵ رد مستقیم و Timeout صفر بود. اجرای CPU پس از اصلاح ۴۷ Busy و ۲۵۶ Timeout دیگر دارد. همهٔ۱۴ main شرط تزریق را رد کردند؛ از جمله P99 تزریق after-t1-a برابر ۶۱٫۱۷۵ ms و before-t1-b برابر ۳۴٫۹۲۵ ms است، نه≤۱۰۰µs. پس افزایش موفق ها یا کاهش تأخیر شرطیِ موفق ها، رفع ReplyError یا قبولی کل بار نیست.

هیچ API، wire، default عمومی، سقف صف/credit، عمر بافر/AsyncSlot، timeout، retry، اولویت Busy/control یا writer/batching تغییر نکرد. `internal/core`، کدک، facade ومرجع منتشرشده ثابت اند. هیچ OS tuning، توقف برنامهٔ دیگران، کامیت/پوش/PR/merge/تگ/انتشار انجام نشده است. GF-602/603 کامل OPEN، ۱۰ Gb/s دومیزبانی BACKLOG، GF-604 HOLD و Performance Gate DISABLED می مانند.

## تغییر کد

### بافر کراندار، بدون تغییر مالکیت یا مهلت

[message_read_buffer.go](../../../internal/gofirst/message_read_buffer.go) یک `bufio.Reader` خصوصی با ۴۰۹۶ بایت فضای داده و metadata ثابت برای هر reader فعال دارد. حافظه تابع تعداد reader های کراندار مالک است؛ صف Application تازه یا افزایش بودجهٔ پیام نیست و Connection/Token آن را نگه نمی دارند. با خروج reader، ارجاع خصوصی بافر نیز تمام می شود. payload های تحویلی همچنان پس از رزرو به حافظهٔ مستقل کپی می شوند؛ دادهٔ نگهداری شده نزد برنامه با fill بعدی یا Close تغییر نمی کند. بدنهٔ بزرگِ پذیرفته شده می تواند مستقیم در حافظهٔ از قبل حساب شده خوانده شود، نه با تخصیص بافر پیش خوانی هم اندازهٔ قاب.

در [readMessages](../../../internal/gofirst/message_reader.go:27)، همان مسیر header/body/discard از این wrapper استفاده می کند. Parse/اعتبارسنجی header، رزرو قبل از تخصیص payload، محدودیت هر دو سطح، برداشت صف، callback و آزادسازی credit تغییر نکرده اند. بافر discard همچنان ۴ KiB است؛ آزمون سقف ۴۰۹۶ برای بدنهٔ ردشده تضعیف نشده است. writer به اتصال اصلی می نویسد و هیچ بافر نوشتن تازه ندارد.

هر fill موفقِ اتصال، زمان Go monotonic خود را نگه می دارد. `Read/ReadFull` در این استفاده فقط بافر خالی را پر می کنند؛ بنابراین بایت های خوانده نشده از همان آخرین fill هستند. پس از مصرف اولین بایت header، مهلت مونتاژ از **زمان مشاهدهٔ آن بایت در fill** محاسبه می شود، نه زمان دیرترِ مصرف از cache. deadline در طول header/body تمدید نمی شود و در پایان قاب طبق قبل پاک می شود. قاب کاملِ موجود در cache قبلاً دریافت شده، اما قاب ناقصِ انتهای cache باید همچنان در همان مهلت مطلق شکست بخورد.

مرزهای `internalIO` و D-041 حذف، گسترده یا دور زده نشده اند؛ خواندن/تنظیم deadline داخل همان مرز امن و بیرون قفل هاست. ساختارهای pending/frame/entry فیلد اندازه گیری یا ownership تازه نگرفته اند. dependency جدیدی اضافه نشده است.

### race واقعی handoff، نه حذف یک آزمون مزاحم

unit کامل اولیه گذشت، ولی race/shuffle×20 اولیه یک بار `TestPhase4ConcurrencyCompletionOverlap` را در انتظار دو callback معطل کرد.۱۹ تکرار دیگر گذشت؛ این شکست و snapshot/log/binary اولیه محفوظ اند، نه PASS نامیده شده اند.

بررسی source و بازبینی مستقل، اشکال قبلی dispatcher را مشخص کردند: Worker توکن ready را از صف مالک برمی دارد، اما پیش از گرفتن قفل entry هنوز running نشده است. اگر در این فاصله کار دوم entry را دوباره ready کند، demand فقط یک واحد دیده می شود. پس از claim اول، helper آماده سازی به دلیل ready بودن قبلی زود برمی گردد؛ callback اول می تواند Worker موجود را مسدود کند و کار دوم با وجود ظرفیت مجاز Worker معطل بماند. Application همین پنجره را دارد؛ شاخهٔ OnBound شمار running را هنگام برداشت زیر قفل مالک ثبت می کند و مشمول آن نیست.

اصلاح حداقلی در [runIncoming](../../../internal/gofirst/message_dispatch.go:40) و[runCompletion](../../../internal/gofirst/message_dispatch.go:144)، بازسنجی demand مالک پس از claim موفق و زیر همان قفل است. سقف Worker و concurrency نشست، FIFO برداشت، حسابداری، عدم اجرای inline و D-041 ثابت اند؛ این بازطراحی pool نیست. آزمون [message_handoff_test.go](../../../internal/gofirst/message_handoff_test.go:13) با مانع entry.mu، برداشت واقعی ready زیر owner.mu و enqueue دوم قبل از آزادکردن مانع، هر دو پنجره را قطعی می سازد. با dispatcher مبنا هر دو شاخه شکست موردانتظار دارند؛ با اصلاح، race×100 هر دو را گذراند:۲۰۰ برگ/۳۰۰ pass-event. این رفع صحت، نه ادعای سهم عددی آن در بهبود کارایی است.

دو آزمون قدیمی نیز به مانع واقعی متکی شدند: checkpoint بدنه بعد از رزرو برای آزمون lifetime اعتبار، و مشاهدهٔ LateResponses یک marker برای اثبات **پردازش** قاب قبلی. پایان peer.Write با پیش خوانی دیگر چنین اثباتی نیست. assert های ظرفیت، بازگشت اعتبار واندازهٔ discard حفظ شدند.

## صحت و شکست های محفوظ

شواهد نهایی در `artifacts/r5-io-fix-20261229/correctness-final.json` و log های نام برده در آن هستند؛ ورودی های کد پس از این گیت ها و در تمام capture ها ثابت ماندند.

| بررسی نهایی | نتیجهٔ ثبت شده |
|---|---|
| `go test -count=1 ./...` | ۴۷۴Test اصلی/۱۴۴۸برگ و۲Example موفق؛۶skip صریح |
| `internal/gofirst` در همان unit | ۱۷۱اصلی/۸۹۱برگ،صفرfail/skip |
| race/shuffle×20 روی ریشه،gofirst وwire | ۳۹۴۰اصلی/۱۸۹۲۰برگ و۱Example،صفرfail/skip |
| سهم gofirst در تکرارrace | ۳۴۲۰اصلی/۱۷۸۲۰برگ |
| `make ci` | `Pre-merge gate (make ci): PASS`؛golden C++ وGo codec نیزPASS |
| ابزار ارزیابی Python | ۶۶آزمون،OK |
| ابزارGo زیرrace | ۴۵اصلی/۶۴برگ موفق؛۱skip diagnostic |
| cluster زیرrace | ۲آزمونe2e موفق |
| regression قطعی handoff | dispatcher مبنا:۲شکست موردانتظار؛fixed×100:۲۰۰برگ موفق |
| smoke واقعی TCP باrace | warmup۱۰۰+measurement۲۰۰،هر۳۰۰درخواست موفق؛reconcile کامل |

skip های unit عبارت اند از MemoryStabilitySoak، ReconnectSoak، TargetWorkload، دو interop زندهٔ C++ و TestPacingDiagnostic؛ اجرای سنگین/همتای زنده ادعا نشده است. ابزار race نیز همان diagnostic opt-in را skip دارد. هشدارهای unused-parameter کامپایل golden C++ در log محفوظ اند و golden PASS است. شمارش برگ تمام ancestor های نام های slash دار را حذف می کند؛ pass-event والد و برگ باهم، تعداد برگ نیست. Example به اشتباه ۲۰ بار شمرده نشده است.

آزمون های جدید در [message_read_buffer_test.go](../../../internal/gofirst/message_read_buffer_test.go) پوشش می دهند:۶۴ قاب هم بسته، قطعه های ۷ بایتی، `n>0` همراه EOF/خطای نهایی، بافر ثابت، زمان تازه در fill بعدی، مالکیت payload پس از fill های بعدی و Close، قاب کامل همراه header/body ناقص بعدی با deadline مشترک، و discard پاسخ بزرگ/دیررس با پاسخ معتبر و control بعد از آن. هر دو نقش Client/Server آزموده شدند. در fixture هم بستهٔ۶۴ قاب ۱۰۲۴ بایتی، خواندن های header/body حداکثر ۱۷ خواندن زیرین دارند، نه سه خواندن برای هر قاب؛ این شمار syscall واقعی workload نیست.

## طرح مقایسه

۱۴ main واقعی به ترتیب جدول بعد، تماماً loopback و candidate، payload ۱۰۲۴، Async، GOMAXPROCS=6 برای هر فرایند، warmup=1s، measurement=5s، drain≤35s، spin-window=100us و RequestTimeout پیش فرض ۳۰ s بودند. نرخ ۱۰۰ هزار است مگر دوکنترل ۵۰ هزار؛ نشست ۱ است مگر T10. ترتیب متوازن T/۱، before/after/after/before است؛ control های دیگر ودو CPU جدا هستند، نه انتخاب بهترین capture. هیچ تحلیل سنگین یاگیت تست هم زمان با بار نبود؛ reconcile، audit و pprof پس از اتمام تمام بارها اجرا شدند.

CLI قبل دوباره از ورودی های ثابت ساخته شد و بایت به بایت با کنترل §119 برابر است. CLI پس، محصول واقعی نهایی است و trace مرحله ای ندارد. CPU ها از wrapper فقطِ Go test برای اجرای همان CLIlogic و pprof استفاده می کنند؛ کنترل CPU قبل، reader/dispatcher تولیدی را با source مبنا overlay و helper بافر تازه را ازساخت حذف می کند. هیچ فایل مجازی در cmd/r5 واقعی ایجاد نشده است. دو wrapper با CLI مقایسهٔ عددی یکسان فرض نشده اند.

smoke جدا، باینری race با GOMAXPROCS=2، نرخ ۱۰۰۰، warmup=100ms و measurement=200ms است؛ آزمون فرایندی، نه کارایی/صلاحیت مولد. verdict آن INCONCLUSIVE وشرط تزریق به دلیل پنجرهٔ غیرثانیه ای NOT_QUALIFIED است.

raw استاندارد دو طرف CLOCK_MONOTONIC مشترک با boot ID و time namespace برابر دارد؛ MonoNS=WallNS در تمام رکوردهای این audit تأیید شد. WallNS این scope، UTC نیست. هیچ timestampِ epoch خصوصی Go ازدوفرایند تفریق و با raw مخلوط نشده؛ هیچ PTP/clock.csv یا RTT/2 ساختگی وجود ندارد.

## نتیجهٔ کل measurement؛ شکست ها حذف نشده اند

| capture | موفق | رد مستقیم | Busy | Timeout | P99 دقیق تزریق µs |
|---|---:|---:|---:|---:|---:|
| before-t1-a | 297001 | 202999 | 0 | 0 | 1914.697 |
| after-t1-a | 487250 | 12542 | 0 | 208 | 61174.780 |
| after-t1-b | 496836 | 3102 | 0 | 62 | 352.151 |
| before-t1-b | 335974 | 164026 | 0 | 0 | 34924.811 |
| before-50k | 223733 | 26267 | 0 | 0 | 147.435 |
| after-50k | 249996 | 4 | 0 | 0 | 130.601 |
| before-t10 | 500000 | 0 | 0 | 0 | 128.939 |
| after-t10 | 500000 | 0 | 0 | 0 | 126.352 |
| before-p1 | 271712 | 228288 | 0 | 0 | 862.410 |
| after-p1 | 489310 | 10690 | 0 | 0 | 279.224 |
| before-m1 | 296825 | 203175 | 0 | 0 | 615.169 |
| after-m1 | 470439 | 29561 | 0 | 0 | 309.269 |
| before-cpu | 347643 | 152357 | 0 | 0 | 537.341 |
| after-cpu | 496425 | 3272 | 47 | 256 | 345.815 |

هر ردیف ۵۰۰۰۰۰ عرضه دارد، جزدو ۵۰ هزار با ۲۵۰۰۰۰ عرضه. مجموع ۶۵۰۰۰۰۰ عرضه =۵۴۶۳۱۴۴ موفق +۱۰۳۶۲۸۳ رد +۴۷ Busy +۵۲۶ Timeout. wrong/duplicate/internal-error/mismatch، unclassified/unoffered/without-result صفرند. هر ۳۰ فرایندِ main+smoke، exit=0 دارد؛ این، PASS سلامت نیست.

۱۲ main تک نشست REJECT_HEALTH هستند؛ دو T10 در measurement رد/Busy/Timeout ندارند، اما root INCONCLUSIVE وشرط تزریق نامعتبر است. **هیچ‌یک از ۱۴ main شرط تزریق را نگذرانْد.** سه capture before-t1-b/before-cpu/after-cpu هرکدام ۴ عرضه بعد از مرز measurement دارند؛ slip آخر به ترتیب ۱۷۱۵۰/۱۰۷۲۰/۴۳۷۴۲ ns است. اعداد P99 جدول quantile دقیق raw هستند، نه کران histogram. در measurement، ۳۲ close عمدی و ۳۲ close با intent نامعلوم داریم؛ unexpected=0 این ابهام را حذف نمی کند.

موفقیتِ تجمیعی دو T/۱ بدون پروفایل از ۶۳۲۹۷۵/۱۰۰۰۰۰۰، ۶۳٫۳۰٪، به ۹۸۴۰۸۶/۱۰۰۰۰۰۰، ۹۸٫۴۱٪، رسید. این حدود ۵۵٫۵٪موفق بیشتر در همین cohort است، نه rate قطعی/پایدار یا برآورد population. تمام ۲۷۰ Timeout این جفت پس از اصلاح رخ داده اند؛ این تبدیلِ بخشی از فشار ازرد پذیرش به شکست پاسخ نیز محفوظ است.

### warmup، جدا و با همهٔ شکست ها

| capture | موفقwarmup | رد | Busy | Timeout |
|---|---:|---:|---:|---:|
| before-t1-a | 51940 | 48060 | 0 | 0 |
| after-t1-a | 99767 | 91 | 0 | 142 |
| after-t1-b | 80946 | 19054 | 0 | 0 |
| before-t1-b | 53264 | 46512 | 64 | 160 |
| before-50k | 45068 | 4932 | 0 | 0 |
| after-50k | 47019 | 2981 | 0 | 0 |
| before-t10 | 100000 | 0 | 0 | 0 |
| after-t10 | 97755 | 0 | 2245 | 0 |
| before-p1 | 48249 | 51751 | 0 | 0 |
| after-p1 | 97365 | 2635 | 0 | 0 |
| before-m1 | 60112 | 39888 | 0 | 0 |
| after-m1 | 89627 | 10373 | 0 | 0 |
| before-cpu | 49694 | 50306 | 0 | 0 |
| after-cpu | 87173 | 12827 | 0 | 0 |

مجموع warmup ۱۳۰۰۰۰۰ عرضه =۱۰۰۷۹۷۹ موفق +۲۸۹۴۱۰ رد +۲۳۰۹ Busy +۳۰۲ Timeout. after-t10 با ۲۲۴۵ Busy در warmup، «کاملاً سالم» نیست، با وجود measurement بدون شکست آن. بعد از warmup دارای Timeout، drain ۳۰ ثانیه ای می تواند idle/شروع measurement بعدی را نیزمتفاوت کند؛ این کنترل های میزبان مشترک آزمایش اختصاصیِ کم نویز نیستند.

## زمان raw موفق ها، نه کل درخواست ها

این جدول تمام زنجیره های **موفقِmeasurement** هر capture را، نه نمونهٔ منتخب مرحله ای، تطبیق می دهد. ردها و Busy/Timeout از latency شرطیِ موفق ها بیرون اند، اما درجدول سلامت بالا حاضرند؛ tail شکست ها با این میانگین ها پنهان نشده است. سه قطعهٔ هرشناسه دقیقاًبه Offer→Completion جمع می شوند. همبستگی با ID/session/phase/direction است؛ ConnectionID دوفرایند برابر فرض نشده است.

| capture | Offer→Handler میانگین µs | Handler→Reply-return µs | Reply-return→Completion µs | Offer→Completion µs | P99 Offer→Completion µs |
|---|---:|---:|---:|---:|---:|
| before-t1-a | 122.451 | 2.423 | 8392.307 | 8517.182 | 17905.972 |
| after-t1-a | 337.571 | 2.263 | 234.938 | 574.772 | 6001.265 |
| after-t1-b | 357.281 | 2.263 | 244.984 | 604.529 | 4122.884 |
| before-t1-b | 138.736 | 2.173 | 7376.492 | 7517.401 | 15326.985 |
| before-50k | 327.460 | 2.883 | 6488.505 | 6818.848 | 15328.882 |
| after-50k | 100.945 | 2.544 | 93.793 | 197.283 | 1888.361 |

بخش برگشت پاسخ بسیارکمتر شد، اما در T/۱، Offer→Handler میانگین بزرگ تر شد؛ «همهٔ مسیرها به یک نسبت بهتر شدند» ادعا نمی شود. این مرزها IO/صف/scheduler/kernel را دربر می گیرند و زمان خالص شبکه یا one-way SLA نیستند. پنج موردهم پوشانی منفی Reply-return→Completion درموفق ها ثبت شد:یک مورد درهر ۵۰ هزار، یک before-t10 ودو after-t10. peer می تواند پس از پذیرش Reply برای ثبت رخدادش دیرتر زمان بگیرد، درحالی که پاسخ به source رسیده است؛ این مقادیر clamp/حذف نشده ودرآمار حاضرند، نه خطای clock فرضی.

### خطاهای باقی مانده، با هویت دقیق ولی بدوننوع جدید

`failure-audit.json` زنجیرهٔ شکست را مستقل بررسی کرد: تمام ۵۲۶ Timeout measurement پس از اصلاح، یک Handler ویک ReplyError **همان شناسه** دارند؛ ۱۴۲ Timeout warmupِafter-t1-a نیزهمین زنجیره رادارند. درمجموع ۶۶۸ ReplyError تازه با Timeout همان ID/session/phase/direction متناظرند.۴۷ Busy measurement پس از CPU و ۲۳۰۹ Busy warmup، Handler ندارند و Busy واقعیِ raw هستند.

در before-t1-b، ۱۶۰ Timeout warmup بدون Handler وبدون ReplyError است؛ ازبرابری شمارندهٔBusyDropped برای آن ها هویت قطعی ساخته نشده است. در این study، نوع error برگشتی Reply و snapshot ظرفیت ابزارگذاری نشده اند. بنابراین ۶۶۸ خطای تازه را به طورقطعی ErrCapacity/صف ۲۵۶ نام گذاری نمی کنیم. شاهد typedِ۲۲۲ ErrCapacity در[§119](NETA_GO_R5_T1_STAGE_TRACE_2026-12-29.md) برای همان رخدادهای قبلی محفوظ است؛ نوع ۶۷ خطای تاریخی نیزبازسازی نشده است. بهبود reader، مجوز retry یا نادیده گرفتن این شکست ها نیست.

## CPU، جهت ادامه و حدود انتساب

پروفایل ها باتمام node ها وبدون pruning نگه داشته شدند. اعدادزیر CPU نمونه برداری شده به ثانیه اند؛ cumulative stack ها هم پوشان اند و قابلجمع باهم یا معادل wall delay نیستند.

| شاخص | source قبل | source پس | peer قبل | peer پس |
|---|---:|---:|---:|---:|
| کلCPU sample | 13.91 | 15.27 | 8.04 | 11.11 |
| readMessages،cum | 2.67 | 2.33 | 3.18 | 2.40 |
| syscall.read،cum | 1.30 | 0.99 | 1.87 | 0.89 |
| writeMessages،cum | 3.77 | 4.69 | 1.21 | 4.47 |

پردازش موفق وبار پذیرفته شده پس بسیاربیشتر است؛ کاهشِ بخش read باافزایش throughput سازگاراست، ولی CPU کل کاهش نیافته ودرصدهایپروفایل های با count/drain متفاوت بهبود خالصِ هر پیام نیستند. پروفایل پس به علت Timeout ها حدود ۳۲٫۴/۳۳٫۱ s دیواری دارد، درمقابل ۷٫۰/۷٫۵ s قبل. clock ابزار source نیز ۳٫۶۰ s قبل و ۱٫۸۰ s پس cum دارد؛ ابزار رایگان نیست، اما علت انحصاری شکست تازه معرفی نشده است.

writer اکنون هزینهٔبزرگ IO باقی مانده در این profile است، ولیاز CPU به تنهایی علت هر ReplyError استنتاج نمی شود. ادامهٔ درست، تفکیک نوع خطا/فشار واقعی مسیرارسال پاسخ وسپس تصمیم مستقل برای اصلاح محدود آن است؛ افزایش کور default/صف، retry مخفی یاپذیرش batching پیش ازحفظ deadline/SendState/D-041 مجاز نیست. در این نوبت writer عمداًثابت ماند.

## شواهد ثابت و انتقال

۲ فایل تولیدی موجود، reader/dispatcher، تغییر و ۱ helper تولیدی خصوصی افزوده شد؛ ۲ helper-test موجود تغییر و ۲ فایل آزمون افزوده شدند. از ۲۵۴ ورودی دامنهٔقبل، ۲۵۰ فایل بایت به بایت ثابت اند؛ فقطهمین ۴ موجود فرق دارند. scope نهایی ۲۶۵ Go/Python/shell/root-build ورودی باثر`84638367e7e76a1057665ada09eb6e3b57ea990802a4dbbbff07a3d757e98d3b` است. این scope دوازده shell موجود اضافه، سه Go تازه وچهار descriptor تو درتوی go.mod/sum کمتر از snapshot قبلی دارد؛ چهار descriptor در companion جدا باقبل/بعدبرابر تأیید شدند. union کامل ۲۶۹ ورودی باثر`8b4b98dcdaecbf2aa8019a14883ab4947bcc2978a105cb3afa227f0bb72da9aa` ثابت است. گزارش های قبلی Reply/پذیرش/StageTrace نیزبایت به بایت محفوظ اند.

ledger نهایی ۲۶۲ فایل را تأیید وتمام digest هایش مستقلاًدوباره بررسی کرد. main+race-smoke، ۳۰ فرایند exit=0 و ۳۵۰۱۹۴۵۵ رخداد attempted=recorded، افت/write-error صفر و ۲۲۴۲۸۴۶۴۹۳ بایت events/ready/resources دارند. ledger مقدماتی وگیت/binary v1 شکست خورده جدا محفوظ اند؛ مرجع پایان این نوبت `verification-final.json` است.

| شاهد | SHA-256 |
|---|---|
| CLI before | `a673adac9819bc82a861cf1e5a945a815f14b29dee4901c6a2b80e61b1e25e45` |
| CLI after-final | `afac351063cee7eba8767714b5deacf5bd0896703cc3d2695ee48d7e50b1c255` |
| native before-final | `67bef87f6c45894f4cc049fb76adeead03d7e90d1ae54b275824e00e84e0017d` |
| native after-final | `0e624f5d0355997f138daf4ea89cbd0a1103137bbd0aab1eb82a018401d883a9` |
| native after-race-final | `9b1a7290898626a18bedce987b725cb7f0326e3f36860d9ea72336c83c2cf94d` |
| correctness-final.json | `0776d9969d96f3a577f479f6168a9aff2fc257f667d997ee6aaf695271eae239` |
| handoff-regression.json | `33c67bd3e0125e676b1be95d447e19851eb7f83afbba1ea00d12ac7e8d406c04` |
| result.json | `67def087beab4b14d3b96ff0538f739e85754117bfe24b508a6d4d6b5802a234` |
| analysis.json | `992d3e15fa1a5404720cf99a1a2420f62056821c49e2852bf9e4709af15a5175` |
| failure-audit.json | `dc256a927ed58e46db0cd776b47f38b8cf190141978f738de67b9dcd4f608a15` |
| verification-final.json | `d2c03082010460403668c54da7826d0aa047d34be237a950066e4904e6d9a2e9` |

بسته در `artifacts/r5-io-fix-20261229/` با go.mod مرزی است؛ raw هایهر نقش در `artifacts/r5-io-fix-{label}-20261229-{A,B}/` هستند. ignored ومحلی اند، نه منتقل شده با Git. قبل ازانتقال، داشتن اینبسته روی میزبان مقصد فرض نشود؛ روی مقصد فاقدبسته، آزمون/harness وباینری تازه با hash تازه لازم است. پیش پرواز کامل همچنان حدود ۱٫۱۱۹ TB raw/۶۹۱ GB scratch می خواهد؛ فضای این میزبان برایماتریس/دوام کامل کافی نشده است. بودجهٔexplicit این ۱۴ probe، ۳ GB raw با ۱۰ GiB ذخیره بود وازمدت ۱/۵ ثانیه اجرای کامل ساخته نشده است.

محیط: Go1.27.4، Linux مشترک، `PATH=/usr/local/go/bin:$PATH GOCACHE=/tmp/neta-go-gocache GOWORK=off GOPROXY=off GOTOOLCHAIN=local`؛ گیت ها GOMAXPROCS=2 و main ها ۶ برایهر نقش. فرمان هاازریشهٔمخزن اجرا شدند. این ها سابقه اند، نه مجوزبازنویسی output موجود؛ برای تکرار، پوشه/run-id/output تازه بسازید وتمام literal های artifact path را در harness تازه هماهنگ کنید.

```bash
python3 -I -B artifacts/r5-io-fix-20261229/validate.py
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-io-fix-20261229/capture.py smoke
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-io-fix-20261229/analyze.py smoke
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-io-fix-20261229/capture.py
```

```bash
PATH=/usr/local/go/bin:$PATH python3 -I -B artifacts/r5-io-fix-20261229/analyze.py
```

```bash
python3 -I -B artifacts/r5-io-fix-20261229/failure_audit.py
```

```bash
python3 -I -B artifacts/r5-io-fix-20261229/verify_final.py
```

فرمان دقیق build/overlay در builds-final.json، فرمان هرگیت در correctness-final.json وهر نقش/پورت در result.json محفوظ است. native wrapper با `-test.run=^TestR5IOFixRun$ -test.count=1 -test.timeout=90s` و JSON آرگومان ها در `NETA_R5_IO_ARGS` اجرا شد؛ CPU علاوه برآن `-test.cpuprofile=...` دارد. تطبیق با `scripts/qualification/r5_reconcile.py --a <A> --b <B> --output <fresh.json> --same-host-monotonic` و pprof با `-top -cum -nodecount=0 -nodefraction=0 -edgefraction=0` بود. در capture های CLI اصلی هیچ overlay یا حسگر مرحله ای وجود نداشت؛ overlay کنترل CPU فقط source تولیدی مبنا و wrapper تست را انتخاب می کند. هیچ بار، تحلیل یا عامل پس زمینه باقی نیست.

کنترل پایان ثبت: هر۳۴ردیف عددی جدول های measurement/warmup/macro و۱۱hash جدول با شواهد برابر بود؛۳۷۶پیوند نسبی گزارش وچهار سند زنده و `git diff --check` موفق اند. تمام۲۶۲digest دفتر نهایی و۲۶۵ورودی اصلی دوباره بررسی شدند؛چهارdescriptor مکمل درunion۲۶۹نیز باقبل/بعد برابرند. این کنترل سند،verdict بار یاپذیرش R5 را تغییر نمی دهد.
