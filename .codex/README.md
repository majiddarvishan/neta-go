# neta-go — Engineering Notes

**نام تأییدشده برای کتابخانه Go:** `neta-go` (تصمیم NAM-001، 2026-11-16). مخزن GitHub اکنون `majiddarvishan/neta-go` و مسیر تأییدشده Go Module برابر `github.com/majiddarvishan/neta-go` است؛ Package عمومی ریشه `neta` است. پیاده‌سازی فازهای ۱ تا ۸ کامل و CI-verified شده است.

این پوشه محل ثبت بازبینی‌های فنی، قراردادهای پروتکل، برنامه تسک‌ها و یادداشت‌های ادامه کار پروژه است.

## ساختار پوشه

چهار فایل زنده در ریشه‌ی `.codex/` می‌مانند: `README.md`، `TASKS.md`، `DECISION_LOG.md` و `HANDOFF.md`. گزارش‌های تاریخ‌دار از 2026-12-11 (DECISION_LOG §93) در `archive/` هستند:

- `archive/design-2026-11/` — طراحی، Pinex، معماری و گزارش فازهای ۲ تا ۸
- `archive/release-v1.0/` — آماده‌سازی و انتشار v1.0 و مثال‌های Phase D
- `archive/phase-q/` — Phase Q (QA، QCOR، QENV، ORD)
- `archive/rev-2026-12/` — بازبینی معماری/کارایی/سهولت استفاده 2026-12-10

## وضعیت تسک‌ها

- checkpoint جاریِ ذخیره و ادامهٔ 2026-12-29، با مجوز commit/push §126: [HANDOFF](HANDOFF.md). بسته شامل برنامهٔ خروجِ DRAFT،تفکیک داوری محلی،تست/راهنما واطلاعات ادامه است؛لاگ‌ها وrawهای ignored فقطمحلی‌اند. این checkpoint پذیرش R5،تصویب کل برنامه یا مجوز انتشار نیست؛سوابق بستهٔIO/writer در§123 محفوظ‌اند.

- **[TASKS.md — فهرست اصلی تسک‌ها و وضعیت انجام آن‌ها](TASKS.md)** — مرجع واحد برای مشاهده همه فازها، تسک‌های انجام‌شده، باز و مجوزهای پیاده‌سازی.

## بررسی‌ها و مستندات

- [تکمیل شواهد D-020 و D-036 — 2026-12-29](archive/rev-2026-12/NETA_GO_GF_EVIDENCE_2026-12-29.md) · §128؛ مرزهای ظرفیت، نگهداری اعتبار و کنارگذاشتن پاسخ قدیمی در برنامه.

- [اصلاح چهار نقص ممیزی Go-first و شواهد رگرسیون قبل و بعد — 2026-12-29](archive/rev-2026-12/NETA_GO_GF_FIXES_2026-12-29.md) · §127؛ صف ارسال، فرصت پاسخ در Stop، بازیابی پس از Unbind و اعتبار پاسخ.

- [ممیزی D-001 تا D-079، چهار نقص رفتاری و دو کمبود شاهد — 2026-12-29](archive/rev-2026-12/NETA_GO_GF_IMPL_AUDIT_2026-12-29.md) · [پیوست بازتولید مستقل آزمون‌ها](archive/rev-2026-12/NETA_GO_GF_IMPL_AUDIT_PROBES_2026-12-29.md)؛ بدون تغییر کد اجرایی.

- [سه رأی مستقل capture/pacing/health در ابزار محلی — 2026-12-29](../design/R5-TOOLS.fa.md) · §125؛ ۲۲تست متمرکز و۸۳تست ابزار موفق، بدون تغییر حد۱۰۰µs/داوری رسمی یا اجرای بار تازه.

- [پیشنهاد برنامهٔ محدود خروج فاز۶ و منشأ شرط۱۰۰µs — 2026-12-29](archive/rev-2026-12/NETA_GO_PHASE6_EXIT_PLAN_2026-12-29.md) · §124؛ پیش‌نویس با گیت تصمیم و سقف تلاش، بدون تغییر معیارها یا شروع اجرا.

- [اصلاح محدود writer با انتخاب تک‌قابی: کاهش قفل تکراری، صحت کامل و قبل/بعد محلی — 2026-12-29](archive/rev-2026-12/NETA_GO_R5_WRITER_FIX_2026-12-29.md) · §122؛ بدون batching/تغییر سقف یا قرارداد، با حفظ شکست‌های باقی‌مانده و NOT_QUALIFIED بودن R5.

- [تشخیص writer پس از IO: ظرفیت دقیق 820 خطای Reply، زمان صف/Write، burst و CPU — 2026-12-29](archive/rev-2026-12/NETA_GO_R5_WRITER_DIAGNOSIS_2026-12-29.md) · §121؛ تشخیص محلی کامل، بدون اصلاح تولیدی یا پذیرش R5؛ نوع 666 خطای کنترل تازه همچنان ثبت نشده است.

- [اصلاح reader/IO با بافر کراندار وdeadline مطلق،رفعrace handoff ونتیجهٔ قبل/بعد — 2026-12-29](archive/rev-2026-12/NETA_GO_R5_IO_FIX_2026-12-29.md) · §120؛ صحت کامل محلی،بهبود تخلیهٔ موفق ها،با حفظ رد/ReplyError/Timeout ونامعتبر بودن تزریق؛نهپذیرشR5.

- [ردیابی تخلیهٔ تک نشست: انتظار پیش از header مبدأ و علت۲۲۲ReplyError جدیدِ ظرفیت قاب — 2026-12-29](archive/rev-2026-12/NETA_GO_R5_T1_STAGE_TRACE_2026-12-29.md) · §119؛ کنترل های trace خاموش/کم تراکم/source-only،audit مستقل raw و بدون fix تولیدی یا qualification.

- [تشخیص رد پذیرش: اشباع Pending/Async در T و اعتبار پاسخ در P/M، بدون fix تولیدی — 2026-12-29](archive/rev-2026-12/NETA_GO_R5_ADMISSION_DIAGNOSIS_2026-12-29.md) · §118؛ شمارندهٔ کامل و تطبیق raw، با حفظ۹۱Timeout/ReplyError تازه و حدود شواهد.

- [بررسی Reply تک‌نشست: ابزارگذاری معتبر، هشت capture بدون بازتولید خطا، علت تاریخی INCONCLUSIVE — 2026-12-29](archive/rev-2026-12/NETA_GO_R5_T1_REPLY_DIAGNOSIS_2026-12-29.md) · §117؛ بدون fix تولیدی یا بستن مسئله با نبود بازتولید.

- [اصلاح timer/deadline و readiness، شواهد صحت و سنجش TCP پس از اصلاح — 2026-12-28](archive/rev-2026-12/NETA_GO_R5_TCP_FIX_2026-12-28.md) · §114؛ بدون تغییر API/wire/default/ظرفیت‌ها یا ادعای تکمیل R5.

- [علت‌یابی TCP نامزد: timer/pending scan، اعلان مشترک، قفل و admission/Busy — 2026-12-28](archive/rev-2026-12/NETA_GO_R5_TCP_DIAGNOSIS_2026-12-28.md) · §113؛ تشخیص با پروفایل، بدون اعمال fix runtime.

- [R5-LOCAL، علت‌یابی/اصلاح مولد، ثبت واقعی و ارزیابی میزبان فعلی — 2026-12-28](archive/rev-2026-12/NETA_GO_R5_LOCAL_2026-12-28.md) · دستور §112: اجرای۱۰Gb/s در backlog؛ ظرفیت اجرای کامل جدا کنترل می‌شود.

- [R5، مولد/ثبت خام، تطبیق streaming و شواهد محلی ابزار — 2026-12-28](archive/rev-2026-12/NETA_GO_R5_TOOLING_2026-12-28.md) · [راهنمای اجرا/قالب](../design/R5-TOOLS.fa.md)

- [Go-first، فاز۶: پذیرش محلی۶۰۱، مهاجرت/بازگشت و مانع آزمایشگاه R5 — 2026-12-28](archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE6_2026-12-28.md)

- [Go-first، پایان فاز۵: توقف، بازیابی، دامنهٔ خطا و پذیرش۵۰۱تا۵۲۷ — 2026-12-28](archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE5_2026-12-28.md)

- [Go-first، پایان فاز ۴: پذیرش رفتار برنامه، مرزهای امن خطای داخلی و گزارش محدود — 2026-12-28](archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE4_2026-12-28.md)

- [Go-first، پایان فاز ۳: شواهد پذیرش ظرفیت دو سطح، Busy و انتقال — 2026-12-28](archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE3_2026-12-28.md)

- [Go-first، پایان فاز ۲: API عمومی، هویت نسل و شواهد ردیف‌های ۲۰۱ تا ۲۰۹ — 2026-12-28](archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE2_PUBLIC_2026-12-28.md)

- [Go-first، آغاز فاز ۲: زیرساخت Bind، مالکیت نسل و حدود شواهد — 2026-12-27](archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE2_FOUNDATION_2026-12-27.md)

- [Go-first، فاز ۱: مبنای مقایسه، آزمون مستقل پروتکل و صورت‌جلسهٔ استفادهٔ مجدد — 2026-12-27](archive/rev-2026-12/NETA_GO_GO_FIRST_PHASE1_2026-12-27.md)

- [بازبینی فنی Server به زبان Go — 2026-11-16](archive/design-2026-11/SERVER_REVIEW_2026-11-16.md)
- [برنامه تسک‌های Go Client/Server سازگار با Pinex](archive/design-2026-11/PINEX_GO_PORT_TASKS_2026-11-16.md)
- [قرارداد Wire Protocol سازگار با Pinex 1.5.0](archive/design-2026-11/PINEX_WIRE_PROTOCOL_2026-11-16.md)
- [پیش‌نویس طراحی Public API، Config و Timeoutهای neta-go](archive/design-2026-11/NETA_GO_PUBLIC_API_CONFIG_DESIGN_2026-11-16.md)
- [API-004: قرارداد تأییدشده Functional Options و Explicit Override](archive/design-2026-11/NETA_GO_API_004_CONFIGURATION_CONTRACT_2026-11-16.md)
- [API-001: طراحی Public API، Client/Server/Session و Callback (API-001a تأییدشده)](archive/design-2026-11/NETA_GO_PUBLIC_API_001_DESIGN_2026-11-16.md)
- [Performance: قرارداد طراحی و Benchmark Matrix نسخه اول](archive/design-2026-11/NETA_GO_PERFORMANCE_CONTRACT_2026-11-16.md)
- [طراحی Q-008 و Q-009: Resource Admission و Incoming Backpressure](archive/design-2026-11/NETA_GO_RESOURCE_ADMISSION_DESIGN_2026-11-16.md)
- [تصمیم‌های معماری و Bind Validator تأییدشده](DECISION_LOG.md)
- [وضعیت و Handoff پروژه](HANDOFF.md)
- [گزارش اجرای Phase 7 — Live Interoperability و Fault Injection](archive/design-2026-11/NETA_GO_PHASE_7_IMPLEMENTATION_2026-11-17.md)
- [Phase Q — ORD-EVID مدل آماری و شواهد گزارش‌محور](archive/phase-q/NETA_GO_ORD_EVID_REPORT_ONLY_MODEL_2026-11-20.md)
- [Phase Q — آماده‌سازی Observer و محدودیت زمان دریافت سطرها](archive/phase-q/NETA_GO_ORD_LINE_OBSERVER_PREP_2026-11-21.md)
- [Phase Q — تحلیل حساسیت عدم‌قطعیت زمان هر Case](archive/phase-q/NETA_GO_ORD_TIME_UNCERTAINTY_PREP_2026-11-21.md)
- [Phase Q — اعتبارسنجی Fail-Closed شواهد Telemetry](archive/phase-q/NETA_GO_ORD_TELEMETRY_FAIL_CLOSED_PREP_2026-11-21.md)
- [Phase Q — Continuous Case-Time Interval Enclosure](archive/phase-q/NETA_GO_ORD_TIME_INTERVAL_ENCLOSURE_2026-11-21.md)
- [Phase Q — Observer Overhead and Pipe Backpressure](archive/phase-q/NETA_GO_ORD_OBSERVER_OVERHEAD_ANALYSIS_2026-11-21.md)
- [Phase Q — Sampling Cadence Integrity](archive/phase-q/NETA_GO_ORD_SAMPLING_CADENCE_2026-11-21.md)
- [Phase Q — Strict ORD-EVID JSON](archive/phase-q/NETA_GO_ORD_JSON_STRICTNESS_2026-11-22.md)
- [Phase Q — Q-COR-02 Bounded Harness](archive/phase-q/NETA_GO_QCOR02_BOUNDED_HARNESS_2026-11-22.md)
- [Phase Q — Q-COR-03 Fuzz Seed Replay](archive/phase-q/NETA_GO_QCOR03_FUZZ_SEED_REPLAY_2026-11-22.md)
- [بازبینی معماری، Performance و سادگی استفاده — 2026-12-10 (پیشنهادی؛ تسک‌های REV-*)](archive/rev-2026-12/NETA_GO_ARCHITECTURE_PERFORMANCE_USABILITY_REVIEW_2026-12-10.md)

## قاعده اعتبار منابع

- گزارش Server Review بر اساس آرشیو ss7.tgz با SHA-256 ثبت‌شده در گزارش است؛ نه سورس موجود در مخزن.
- برنامه Go Client/Server از آرشیو ارسالی به‌عنوان نمونه قابلیت‌ها استفاده می‌کند.
- مرجع سازگاری Wire Protocol، مخزن C++ Pinex روی شاخه develop و نسخه 1.5.0 است.
- نمونه Go ارسالی از نظر Header پایه به Pinex نزدیک است، اما Bind Type و تفسیر Command Status با Pinex 1.5.0 اختلاف دارد.
- پیش از شروع پیاده‌سازی باید SHA دقیق HEAD شاخه develop در Pinex ثبت شود.

## وضعیت فعلی

**مرجع واحد تسک‌ها:** [TASKS.md](TASKS.md) در پوشهٔ `.codex`. همهٔ تسک‌های اجرایی، وضعیت انجام و شواهد CI در همین فایل هستند؛ فایل تکراری روت حذف شده است.

Phase 1 تا Phase 8 و توسعهٔ اصلی کتابخانه تکمیل شده‌اند. Phase 9 و مستندات انتشار در `main` ادغام شده‌اند و نسخهٔ رسمی **`v1.0.0` در 2026-11-20 منتشر و راستی‌آزمایی شده است**؛ Source و Tag رسمی باید immutable باقی بمانند. Phase Q برای Qualification شواهد و آمادگی محیط ادامه دارد: `Q-COR-01` بسته شده، اما `Q-ENV-01`، `ORD-EVID`، `QA-004/005` و `MEM-004/005/006` همچنان باز/INCONCLUSIVE هستند. اجرای Benchmark/Stress/Soak/Fuzz سنگین، تصویب Baseline/SLA و فعال‌سازی Performance Gate تابع مجوز صریح مالک است. مرجع وضعیت روز، [TASKS.md](TASKS.md) و [HANDOFF.md](HANDOFF.md) هستند.


- [گزارش و Baseline عملکرد Phase 8 و تصمیم نهایی PERF-004](archive/design-2026-11/NETA_GO_PHASE_8_PERFORMANCE_BASELINE_2026-11-17.md)
- [برنامه اجرایی Phase 9 و معیارهای پذیرش](archive/release-v1.0/NETA_GO_PHASE_9_RELEASE_READINESS_PLAN_2026-11-17.md)
- [راهنمای اجرای تست و Performance Automation](archive/design-2026-11/NETA_GO_TEST_AUTOMATION_2026-11-17.md)
