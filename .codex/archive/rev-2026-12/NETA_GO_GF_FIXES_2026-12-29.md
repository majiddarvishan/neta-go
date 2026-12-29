# اصلاح چهار نقص رفتاری Go-first — ۲۰۲۶-۱۲-۲۹

**نتیجهٔ محلی:** چهار نقص [ممیزی](NETA_GO_GF_IMPL_AUDIT_2026-12-29.md) در محدودهٔ [مجوز §127](../../DECISION_LOG.md) رفع شدند. آزمون‌های رگرسیون برای هر چهار مورد روی کد اولیه شکست خوردند و روی ورودی‌های اصلاح‌شده موفق شدند. هیچ نتیجه‌ای دربارهٔ نرخ، تأخیر، R5 یا آمادگی انتشار از این آزمون‌ها استنتاج نمی‌شود.

## نسخه و دامنه

مبنا `fe0f7730777b33e6686a3fced6d715bc0a98dd3e`، شاخهٔ `docs/go-first-design-20261223`، Linux/amd64، Go 1.27.4. شواهد متعلق به **درخت کاری** بالای این مبناست، نه آزمون یک commit جدید یا head نهایی PR. در آغاز، پنج سند و دو گزارش ممیزی از کار قبل در درخت بودند. تغییر اجرایی فقط در `internal/gofirst` است. رابط عمومی، wire، تنظیمات پیش‌فرض، `internal/core` و معیارهای پذیرش تغییر نکردند.

| تسک | اصلاح و مرز آن | آزمون پایدار |
| --- | --- | --- |
| GF-FIX-016 | [Writer](../../../internal/gofirst/message_output.go#L359) در نقطهٔ انتخاب و پیش از واگذاری قاب، لغو Context و مهلت داخلی را زیر همان قفل‌های صف می‌سنجد. [تکمیل یکتا](../../../internal/gofirst/message_state.go#L192) با NotSent، حذف از صف و آزادسازی اعتبار انجام می‌شود. [ثبت Timeout](../../../internal/gofirst/message_timers.go#L28) بین Writer و تایمر مشترک است. رفتار قاب در حال نوشتن تغییر نکرد. | [Sync و Async در سه حالت](../../../internal/gofirst/message_admission_test.go#L15)؛ ابتدا Writer اجرا نمی‌شود و پردازش لغو یا تایمر نمی‌تواند پیش‌دستی کند. اولین قاب مشاهده‌شده باید پیام سالم بعدی باشد. |
| GF-FIX-029 | فقط [کانال پایان Context آغازکننده](../../../internal/gofirst/message_stop.go#L12) ملاک است، نه Context منتظران بعدی. [نقطهٔ پذیرش پاسخ](../../../internal/gofirst/message_output.go#L267) پس از کدگذاری و پیش از ثبت قاب و مصرف فرصت است. اگر مهلت تمام شده اما teardown هنوز انجام نشده، پاسخ با ErrStopping رد می‌شود. | [وقفهٔ کنترل‌شده پیش از بستن شبکه](../../../internal/gofirst/message_admission_test.go#L112)؛ هر دو نقش و هر دو مسیر Reply و SendResponse، با لغو و انقضا. آزمون قبلی منتظر دوم نیز اجرا شد. |
| GF-FIX-022 | [هنگام بستن نسل](../../../internal/gofirst/bind_registry.go#L383) برای نشست در حال تخلیه بازیابی آغاز نمی‌شود. علت اصلی پایان حفظ می‌شود. خطای گذرا و مهلت Enquire خارج از تخلیه همچنان می‌توانند بازیابی را آغاز کنند. | [Unbind عمدی با پاسخ، لغو، سررسید و EOF](../../../internal/gofirst/message_admission_test.go#L154)؛ نبود زمان‌بندی، تلاش و مالک بازیابی در برابر کنترل‌های واقعی شبکه. |
| GF-FIX-034 | [اعتبار پاسخ](../../../internal/gofirst/message_state.go#L183) در پایان خطادار بدون داده، پس از پایان خواندن احتمالی در هر دو سطح برمی‌گردد؛ جایگاه Async تا بازگشت Callback و دادهٔ واقعی پاسخ موفق تا پایان مصرف حفظ می‌شوند. | [لغو پیش از پاسخ و وسط خواندن](../../../internal/gofirst/message_admission_test.go#L65)؛ بررسی اعتبار واقعی هنگام خواندن، پذیرش بعدی با بودجهٔ دقیق و Callback قبلی معطل. |

## شواهد و بازتولید

فرمان‌ها از ریشهٔ مخزن‌اند. فایل‌های محلی زیر `artifacts/gf-fix-127/` در Git نیستند. SHA-256 فهرست ۳۰۵ ورودی کاری (فایل‌های tracked و untracked غیرignored بیرون `.claude` و `.codex` به‌جز پسوندهای `.md` و `.html`) برابر `3385d37bb0d159382691c908fae73a58fe0baf234c34a078042265652b90ab94` است. هش فایل‌های Go تغییرکرده:

```text
7ffbb8fc024b923a3d6d633bf7a455f4b4eca58efa39b4c3a5b874d355e5a812  internal/gofirst/bind_registry.go
48527f079348855ac021d54720afc97b194098d13236564d5537a7094c3a7a36  internal/gofirst/message_output.go
c9b259a2055a4de8b3a800fe2e47e2e20f295eaad847fa34697ecdd8818cbcac  internal/gofirst/message_state.go
d3d967801416eb8bef4d8a290fbe00f89aef0c95a50006a99afb8a4dcce01afe  internal/gofirst/message_stop.go
b1ebd8fb1ec276e1ce523315cffbc139576b5eea156c4df0bb9f36bd3f6b9ebc  internal/gofirst/message_timers.go
f062982afbbb012f1832f7ffec82624bd4d3a825655a53999d172bd17576a10e  internal/gofirst/message_admission_test.go
```

### مقایسهٔ قبل و بعد

```bash
go test -race -overlay=artifacts/gf-audit-fe0f773/final.json -count=10 -json -run '^TestAuditD' ./internal/gofirst
```

همان چهار فایل آزمون با همان SHA-256های [پیوست ممیزی](NETA_GO_GF_IMPL_AUDIT_PROBES_2026-12-29.md) استفاده شدند؛ در میزبان دیگر فرمان خود پیوست آن‌ها را استخراج و اجرا می‌کند. روی مبنای بدون تغییر کد، exit 1: ارسال ناخواسته در ۱۳ از ۴۰ حالت، پذیرش دیرهنگام در ۸۰ از ۸۰، تلاش بازیابی در ۲۰ از ۲۰ لغو/انقضا، و رد درخواست دوم با ۴۱۰۶ بایت اعتبار بلااستفاده در ۱۰ از ۱۰. روی نسخهٔ اصلاحی exit 0: ۱۲۰ اجرای سطح اول و ۴۴۰ زیرآزمون بدون شکست یا skip. اجرای مستقیم پیوست نیز همین شمارش موفق را داشت. فراوانی شکست در زمان‌بندی کنترل‌شده نرخ وقوع در محیط واقعی نیست.

```bash
pat='^Test(WriterRechecksQueuedRequest|UnusedResponseCreditWhileCallbackBlocked|ReplyRejectedBeforeStopTeardown|LocalUnbindNeverStartsReconnect)$'
go test -race -count=1 -json -run "$pat" -overlay=artifacts/gf-fix-127/_before/overlay.json ./internal/gofirst
go test -race -count=1 -json -run "$pat" ./internal/gofirst
```

نگاشت مقایسه فقط پنج فایل تولیدی بالا را با محتوای `git show fe0f7730777b33e6686a3fced6d715bc0a98dd3e:<path>` جایگزین می‌کند؛ فایل رگرسیون نهایی یکسان است. روی نسخهٔ قدیمی exit 1، هر چهار تست و ۱۵ از ۱۶ زیرآزمون شکست خوردند؛ کنترل Unbind موفق از ابتدا درست بود. روی نسخهٔ جدید exit 0، هر چهار تست و ۱۶ زیرآزمون موفق شدند.

### کنترل‌های تکمیلی

```bash
go test -race -count=50 -shuffle=127 -run '^Test(WriterRechecksQueuedRequest|UnusedResponseCreditWhileCallbackBlocked|ReplyRejectedBeforeStopTeardown|LocalUnbindNeverStartsReconnect|Phase5StopIndependentContexts|Phase5ReconnectActualTransportCauses|Phase5ReconnectCausePolicy|Phase5StopInitiatorCancellation)$' ./internal/gofirst
ARTIFACT_DIR=artifacts/gf-fix-127/ci make ci
```

- آزمون متمرکز: `ok`، ۷٫۳۳۷ ثانیه، exit 0. در اجرای اولیه با ۲۰ تکرار، در حالت EOF همتا گاهی پیش از پاک‌کردن deadline نوشتن بسته می‌شد و `io: read/write on closed pipe` به‌جای EOF می‌رسید. تست اکنون قبل از قطع همتا منتظر پایان حسابداری قاب کنترل می‌ماند؛ انتظار EOF حذف نشد.
- `make ci`: اجرای نخست در `go vet ./...` با `undefined: phase5NewClock` متوقف شد. فایل‌های موقت overlay ممیزی مستقل از بستهٔ اصلی شناسایی شده بودند. نمونه‌ها بدون تغییر محتوا در `_overlay` جدا شدند و پیشوند مسیر موقت در دستور پیوست به `_gf-replay-` تغییر کرد. هیچ بستهٔ واقعی فیلتر و هیچ مرحلهٔ CI حذف نشد. اجرای مجدد exit 0: `Correctness result: PASS`، پوشش بستهٔ Go-first برابر ۹۳٫۶٪، ساخت نمونه‌ها، تبادل Request/Response و یک‌طرفه و توقف عادی موفق، `Wire compatibility result: PASS` و `Pre-merge gate (make ci): PASS`. هشدار پارامتر استفاده‌نشده در fixture مرجع C++ مانع تطبیق نشد. این گیت جایگزین اجرای لازم روی head نهایی PR نیست.

```bash
go test -race -shuffle=127 -count=20 -json ./internal/gofirst ./test/phase2 ./test/phase6
```

اجرای گستردهٔ سه بسته با ترتیب تصادفی ثابت و ۲۰ تکرار: exit 0، تعداد ۳۷۴۰ اجرای تست سطح اول و ۱۸۳۰۰ رخداد زیرآزمون موفق، بدون skip، fail یا گزارش DATA RACE. آزمون‌های عملکرد و دوام R5 اجرا نشدند. کمبود شواهد D-020 و D-036 موضوع این چهار اصلاح نبود.

SHA-256 لاگ‌های محلی:

```text
e46f30377a88d9e60bd791ecefd2da081e5f496be11930f6dd646f6a70d7cd2a  race20.jsonl
70619d844236b5aa6678513592bfa8fe80b982c38110e98cdef22fc4311a39a7  before-audit.jsonl
97c95f5853869aa81003bd522444a354fa570257f3385574e5d91d019ed5bcaf  after-audit.jsonl
0876e38700e0ac5057e1e91376a73561c2baca663be8ac8756076f695866ddf0  old-regression.jsonl
94053197382e1bdf8d87ec0dc4639b0d72bed514bf13650bffd02b8cc5e6750d  new-regression.jsonl
51be18335f5cc4ff29e0cd8965539ad82ed55bba09207b1f95f9664eb288f10e  focused.log
94ba7f1c1d12d1b01b0c52d9d0874fc78cd896a13339ad8278a853eb169a6d44  ci-retry.log
```
