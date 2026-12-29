# تکمیل شواهد D-020 و D-036 — ۲۰۲۶-۱۲-۲۹

**نتیجهٔ محلی §128:** هر دو [کمبود شاهد ممیزی](NETA_GO_GF_IMPL_AUDIT_2026-12-29.md#L35) برطرف شد. در D-020، سقف‌های نشست و کل نمونه جداگانه اعمال شدند و اعتبار دادهٔ در حال مصرف زود برنگشت. در D-036، برنامه نتیجهٔ قدیمی را کنار گذاشت و همتای TCP فقط پاسخ تازه را گرفت. چهار نقص رفتاری قبلاً در [§127](NETA_GO_GF_FIXES_2026-12-29.md) اصلاح شده بودند.

[دامنهٔ مصوب](../../DECISION_LOG.md#L2173): سه فایل تست و مستندات، بدون تغییر تازه در کد تولیدی، API، wire یا پیش‌فرض‌ها. شاخهٔ `docs/go-first-design-20261223`، مبنا `fe0f7730777b33e6686a3fced6d715bc0a98dd3e`، Go 1.27.4 روی Linux/amd64. نتیجه برای **درخت کاری شامل تغییرات §127** است، نه خود commit مبنا یا head نهایی PR. آزمون بار R5 اجرا نشد؛ GF-602 و GF-603 باز و تصمیم انتشار GF-604 در HOLD است.

## GF-EVIDENCE-020 — ظرفیت و آزادسازی

[معیار D-020](../../../DESIGN-DECISIONS.fa.md#L282) · [پیش‌فرض‌ها](../../../internal/gofirst/settings.go#L54) · [ردیف ۳۰۱](../../../design/IMPLEMENTATION-PLAN.fa.md#L119). مقادیر دوتایی صف به‌ترتیب ورودی و خروجی‌اند. هر اندازهٔ قاب شامل ۱۰ بایت سرآیند است.

| منبع | نشست پیش‌فرض | کل نمونهٔ پیش‌فرض | نشست سفارشی | کل نمونهٔ سفارشی |
| --- | ---: | ---: | ---: | ---: |
| تعداد قاب صف با قاب ۶۴ بایتی | ۲۵۶ / ۲۵۶ | ۶۵۵۳۶ / ۶۵۵۳۶ | ۸ / ۱۰ | ۱۲ / ۱۵ |
| حجم صف با قاب ۱ MiB، برحسب MiB | ۴ / ۴ | ۲۵۶ / ۲۵۶ | ۲ / ۳ | ۳ / ۶ |
| Pending و AsyncSlots، هر کدام | ۵۱۲ | ۳۲۷۶۸ | ۶ | ۹ |
| ResponseBytes، برحسب MiB | ۶۴ | ۵۱۲ | ۲ | ۳ |
| ApplicationBytes، برحسب MiB | ۱۶ | ۵۱۲ | ۲ | ۳ |

- **حسابداری صف، ۱۶ حالت:** [آزمون دو جهت](../../../internal/gofirst/resource_limits_test.go#L49) مسیرهای رزرو و آزادسازی را بدون transport اجرا می‌کند. در مرز نشست، کل نمونه ظرفیت دارد. برای اشباع کل نمونه با ظرفیت محلی آزاد، در تنظیم پیش‌فرض ۵۱۲ نشست هر کدام ۱۲۸ قاب کوچک یا ۱۲۸ نشست هر کدام دو قاب بزرگ دارند؛ در تنظیم سفارشی سه نشست سهم برابر دارند. قاب اضافه با حداقل طول `ErrCapacity` می‌گیرد؛ مصرف تغییر نمی‌کند، علت رد ورودی کنترل می‌شود و پس از آزادسازی، پذیرش دوباره ممکن است. بافر خروجی مشترک و فقط‌خواندنی است؛ این سنجش، تخصیص صدها MiB حافظه یا انتقال آن روی TCP نیست.
- **بودجهٔ دادهٔ در حال استفاده، ۴ حالت:** [آزمون ApplicationBytes](../../../internal/gofirst/resource_limits_test.go#L127) یک نوشتن جاری در هر نشست را از صف خارج می‌کند. اعتبار داده همچنان مصرف می‌شود و هر دو جهت در سقف رد می‌شوند. برای رسیدن به بودجهٔ پیش‌فرض ۱۶ MiB نشست، فقط سقف صف خروجی در تست به ۲۰ MiB افزایش یافت؛ با صف‌های پیش‌فرض، ظرفیت صف زودتر تمام می‌شود. در سطح کل نمونه، ۵۱۲ نوشتن جاری یک‌مگابایتی با سقف‌های پیش‌فرض محاسبه شد.
- **درخواست و تحویل نتیجه، ۸ حالت:** [پذیرش واقعی RequestAsync و پایان نوشتن شبیه‌سازی‌شده](../../../internal/gofirst/resource_delivery_test.go#L37). رزرو کامل پاسخ در نشست پس از ۶۴ درخواست پر می‌شود؛ برای تفکیک Pending از آن، `WithMaxResponseBytes(1)` به‌ازای هر درخواست ۱۱ بایت رزرو می‌کند. در کل نمونه، ۱۲۸ نشست × ۲۵۶ درخواست برای Pending و ۱۶ نشست × ۳۲ رزرو کامل برای ResponseBytes استفاده شد. بررسی داخلی ظرفیت Sync به AsyncSlots وابسته نیست. پس از لغو، Pending و اعتبار پاسخ بدون داده برگشتند؛ جایگاه Async تا پایان Callback حفظ شد. پذیرش مجدد، تعداد تحویل‌ها و صفر شدن اعتبارها بررسی شدند.
- **مسیر واقعی Reader، Writer و Callback، ۴ حالت:** [Client روی net.Pipe](../../../internal/gofirst/resource_delivery_test.go#L142) با Callback معطل و نوشتن مسدود، هر دو صف را هم‌زمان تا سقف تعداد یا حجم پر کرد. خروجی اضافه رد شد و برای ورودی اضافه پاسخ Busy رسید. در حالت بزرگ پیش‌فرض، دو صف ۴ MiB و دو قاب در حال استفادهٔ ۱ MiB در هر دو سطح مجموعاً ۱۰ MiB مصرف داشتند. پس از تخلیهٔ خروجی ۵ MiB و پس از پایان پردازش ورودی صفر باقی ماند. این آزمون، انتقال در حافظه است، نه اجرای بار شبکه.

## GF-EVIDENCE-036 — نتیجهٔ قدیمی با شمارهٔ مشترک

[معیار D-036](../../../DESIGN-DECISIONS.fa.md#L614) · [ردیف ۴۰۹](../../../design/IMPLEMENTATION-PLAN.fa.md#L143). [نمونهٔ اجرایی](../../../test/phase2/stale_response_test.go#L35) و [آزمون TCP](../../../test/phase2/stale_response_test.go#L56) از یک جدول برنامه به‌ازای هر اتصال استفاده می‌کنند. یک حلقهٔ برنامه ورود درخواست و نتیجهٔ پردازش را به‌ترتیب رسیدگی می‌کند؛ کلید جدول Sequence است و هویت کار، دو درخواست هم‌شماره را متمایز می‌کند.

روی همان `ConnectionID` و در همان جهت، A و سپس B با Sequence برابر ۴۲ ثبت شدند. نتیجهٔ A بعد از ثبت B آماده شد؛ [برنامه](../../../test/phase2/stale_response_test.go#L91) بدون فراخوانی ارسال و بدون اتکا به خطای کتابخانه آن را کنار گذاشت. پس از پذیرش پاسخ B، یک پیام عادی در همان صف FIFO قرار گرفت. همتا دقیقاً پاسخ `0x82` با وضعیت صفر، شمارهٔ ۴۲ و بدنهٔ B و بلافاصله پیام نشانه را خواند. این کنترل به مهلت سکوت یا اولویت قاب کنترلی متکی نیست. هر هشت ترکیب Client/Server، V1/V2 و Reply/SendResponse روی TCP محلی اجرا شدند.

دو کنترل مستقل نیز تکرار شدند: [تکرار شماره به‌تنهایی مرجع قبلی را باطل نمی‌کند](../../../internal/gofirst/phase4_ownership_test.go#L59) و [مالک نامرتبط یا جایگزینی اتصال، پاسخ قدیمی را به نسل جدید منتقل نمی‌کند](../../../test/phase2/public_messages_test.go#L528).

## فرمان‌ها و نتیجه

از ریشهٔ مخزن، روی همان ورودی‌های کاری:

```bash
go test -race -shuffle=128 -count=20 -json -run '^(TestD020.*|TestD036.*|Example_discardStaleResult|TestPhase4OwnershipSavedRepliesAndRepeatedSequence|TestPhase2PublicOldReplyAndTokenCannotReachReplacement)$' ./internal/gofirst ./test/phase2
```

خروجی JSON، exit 0: `internal/gofirst` در ۱۵٫۱۱۱ ثانیه و `test/phase2` در ۱٫۱۷۹ ثانیه موفق شدند. ۷ تست اصلی × ۲۰ = ۱۴۰ اجرا؛ ۸۸۰ اجرای زیرآزمون شامل ۶۴۰ برای D-020، ۱۶۰ برای D-036 و ۸۰ برای کنترل جایگزینی اتصال. مثال یک بار اجرا شد (`A discarded: true` و `reply: B`). صفر skip، fail یا گزارش DATA RACE.

```bash
ARTIFACT_DIR=artifacts/gf-evidence-128/ci make ci
```

خروجی نهایی، exit 0:

```text
Correctness result: PASS
PASS: coverage, example builds, loopback Request/Response, one-way event and graceful shutdown
Wire compatibility result: PASS
Pre-merge gate (make ci): PASS
```

پوشش `internal/gofirst` در این اجرا ۹۳٫۷٪ بود. هشدار پارامتر استفاده‌نشده در fixture مرجع C++ مانع تطبیق نشد. در اولین اجرای توسعه‌ای `go test -count=1 -run '^TestD020' -v ./internal/gofirst` کامپایل تست با `use of promoted field phase3InboundBound.conn ... requires go1.27 or later` شکست خورد. مقداردهی صریح ساختار توکار جایگزین شد و نسخهٔ زبان در `go.mod` همان ۱٫۲۳ ماند.

## شناسهٔ ورودی‌ها و لاگ‌ها

هر ۳۰۵ ورودی §127 پیش و پس از اجرا با فهرست قبلی تطبیق داشتند. فهرست جدید، نام‌های مرتب‌شدهٔ فایل‌های tracked و untracked غیرignored بیرون `.claude/` و `.codex/` به‌جز پسوندهای `.md` و `.html`، شامل ۳۰۸ ورودی است. فایل‌های شواهد در `artifacts/gf-evidence-128/` محلی و خارج از Git هستند. SHA-256 سه تست افزوده‌شده، فهرست و لاگ‌ها:

```text
7c2f240c7eb283959b77be87fc3448da460129f6f34adb9c025ab8688ddafdca  internal/gofirst/resource_limits_test.go
b5949eb0ec21e9e0b8cdc3484609bcf2d31690666948ae2831e1422655e93b1f  internal/gofirst/resource_delivery_test.go
927a1b099bdca4e3de33aab6cece9023f7b91177b1fdcc6946e533d61903464b  test/phase2/stale_response_test.go
2370391ae16db54581e59e8aa5e48aa71b84ff79076da2cdd69277c1a5b6899d  inputs.sha256
67a6d76291d07c0b1119a1afd5e3953fc9d63e67861f64d9222e8c46f45f0108  focused.jsonl
46ee62ff4a8129d1332722aeceb3de5dd4f0bfc26643cd63b5bd9e0b85d2bd9a  ci.log
8d854856d7b2b4c1a8382b96c911172b8012c8570bd03ee8d8e0bbb06f4b2efa  first-d020.log
```
