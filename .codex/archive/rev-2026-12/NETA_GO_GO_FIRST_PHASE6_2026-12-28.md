# Go-first — فاز۶، ارزیابی و تصمیم مهاجرت (۶۰۱تا۶۰۴)

> **جهت جاری §112 (۲۰۲۶-۱۲-۲۸):** صاحب پروژه ارزیابی همین سیستم، ثبت نتیجه و اصلاح jitter مولد را خواستند و اجرای دومیزبانی۱۰Gb/s را به backlog بردند. [گزارش R5-LOCAL](NETA_GO_R5_LOCAL_2026-12-28.md) مرجع این ادامه است؛ آزمایشگاه دیگر مانع شروع probe محلی نیست. کمبود فضای خام/sort، اجرای کامل۷۵آزمون/دوام را جدا محدود می‌کند. یادداشت‌های زیر سابقهٔ پذیرش۶۰۱ و دستورهای قبلی‌اند، نه وضعیت جاری ابزار یا ممنوعیت اجرای محلی. هیچ probe کوتاه معادل کامل D-078 یا تصمیم انتشار نیست.

> **ادامهٔ ابزار R5، §110 (۲۰۲۶-۱۲-۲۸):** مولد/ثبت خام و تطبیق streaming در نوبت بعد تکمیل و با تست‌های محلی بررسی شدند؛ [گزارش جدید](NETA_GO_R5_TOOLING_2026-12-28.md) مرجع جاری این زیرکار است. شرط ظرفیت/jitter مولد هنوز احراز نشده و اجرای اصلی تا آماده‌شدن آزمایشگاه معوق است.۶۰۲/۶۰۳ باز/NOT_RUN و۶۰۴ HOLD می‌مانند. عبارت‌های «ابزار کامل پیاده نشده» در متن زیر سابقهٔ زمان ثبت۶۰۱ هستند، نه وضعیت پیاده‌سازی فعلی.

ثبت ادامه:۲۰۲۶-۱۲-۲۸،§108. دستور آغاز همین چهار معیار و سپس «ادامه بده کار رو» اعمال شد. **فاز۶ کامل نشده است.** ردیف۶۰۱ با شواهد محلی بسته شد؛ سه ردیف دیگر بازند. مجوز بار/دوام مصوب صادر شده است، اما محیط و زنجیرهٔ اندازه‌گیری احراز نشده‌اند. هیچ Commit/Push/PR/انتشار، تغییر تگ، تغییر C++ یا بار R5 انجام نشد. تغییرات فاز۴و۵ و `.vscode/` محفوظ‌اند.

## وضعیت هر معیار

| ردیف | وضعیت | خروجی و محدودیت |
| --- | --- | --- |
|۶۰۱|DONE_LOCAL|رفتار فاز۱تا۵، raw V1/V2، mixed-version Go در هر دو جهت، race×20 و نمونه‌های عمومی روی ورودی‌های ثابت؛ مصرف‌کنندهٔ مرجع و نامزد جدا ساخته/اجرا و باینری‌ها هش شدند. C++ زنده جزو شاهد نیست.|
|۶۰۲|OPEN / BLOCKED_ENVIRONMENT_AND_INSTRUMENTATION|دفتر۷۵اجرا، ترتیب و شروط D-078 و کنترل اولیهٔ میزبان ساخته شد. قواعد داوری روی دادهٔ synthetic آزموده شد. دو میزبان واجد شرایط، لینک/ساعت، raw collector/مولد و صلاحیت۱۲۰هزار هنوز آماده/احراز نشده‌اند؛ همه۷۵رأی NOT_RUN.|
|۶۰۳|OPEN / BLOCKED_ENVIRONMENT_AND_INSTRUMENTATION|برنامهٔ دوام T/۱۰۰نشست،۷۲۰میلیون درخواست،۲۴پنجره و بی‌باری‌ها ثبت است؛ اجرا نشده.|
|۶۰۴|OPEN / REPORT_READY_DECISION_PENDING|[گزارش اختلاف API، انتقال و بازگشت](../../../design/MIGRATION-AND-ROLLBACK.fa.md) با نمونه‌های کامپایل‌شده آماده است. پیشنهاد فنی HOLD؛ نتیجهٔ R5 و تصمیم مستقل صاحب پروژه برای انتشار هنوز نیست.|

درخواست اطلاعات A/B، روش دسترسی، رابط و PTP/کران ساعت با ابزار سؤال ارسال شد. پیام بعدی صاحب پروژه دستور ادامه بود و این مشخصات را تعیین نکرد؛ هیچ میزبان شخصی/شرکتی یا آدرس نامعلومی حدس زده و استفاده نشد. [راهنمای آزمایشگاه](../../../design/R5-LAB-RUNBOOK.fa.md) اطلاعات و گام بعد را مشخص می‌کند.

## اصلاح شمارش برگ‌های شواهد قبلی

تعریف قبلیِ leaf در ابزارهای فاز۴/۵ فقط parent مستقیم نام Test را می‌دید. وقتی `t.Run` نامی مثل `V1/uni` را یک‌جا می‌داد و رویداد والد میانی وجود نداشت، آزمون اصلی هم اشتباهاً leaf شمرده می‌شد. این صرفاً ایراد شمارش بود؛ هویت/تعداد run/pass، نتیجه و hash هیچ log تغییر نکرد. manifestهای اصلی دست‌نخورده‌اند و `counting-errata.json` کنار شواهد۶۰۱، به logهای اصلی با SHA ارجاع می‌دهد؛ SHA اصلاحیه=`3f4b2060c521e96a33c136ea80f5fb36d5fc0e91f78647cd5f6f95278083907a`.

| شاهد | اصلی صحیح | برگ صحیح | برگ گزارش‌شدهٔ قبلی |
| --- | ---: | ---: | ---: |
| فاز۴ focused |۴۴|۴۷۵|۵۰۰|
| فاز۴ race×20 +Example|۳۱۰۱|۱۶۹۰۱|۱۷۸۸۱|
| فاز۵ focused|۲۰|۱۵۰|۱۶۰|
| فاز۵ race×20 +Example|۳۵۰۱|۱۹۹۰۱|۲۱۰۸۱|

ازاین‌پس شمارش برگ در۶۰۱، همهٔ اجداد مسیر نام Test را لحاظ می‌کند. تعداد معیارهای پذیرفته‌شده یا آزمون اصلی عوض نشده است؛ فقط این آمار تصحیح شد. برای آمار جاری از گزارش۶۰۱/اصلاحیه استفاده کنید؛ ابزار و manifest تاریخی برای بازتولید وضعیت زمان خود حفظ شدند.

## نسخهٔ نامزد و حکم۶۰۱

- HEAD پایه: `fc49273a9af043dc98738d407617dc9a6f28fa59`، شاخه `docs/go-first-design-20261223` + working tree فاز۴/۵ و ابزارهای فاز۶؛ نه SHA کامیت نهایی/PR.
- 253 ورودی ثابت، اثرانگشت SHA256=`3eeba5e31d361a9f2ec906ba494a3e79ed0a4b47f6894073ebc54621e5850b74`؛ manifest SHA256=`deb1e56bd748eff8cd60afbaa183e2acfc3c93acbcbaa03b8d2858dae079e8d4`.
- UTC `2026-12-28T11:52:17.444149+00:00` تا `2026-12-28T11:55:25.981663+00:00`؛ Go `go version go1.27.4 linux/amd64`. correctness با GOMAXPROCS=2، آفلاین و cache قابل‌نوشتن اجرا شد؛ این تنظیم R5 نیست.
- عمومی mixed-version: 2 اصلی/8 برگ؛ دو جهت × V1/V2 × Uni/Bi، Sync/Async/one-way با مانع بعدی و push در Bi.
- race/shuffle×20 روی `internal/gofirst` و بسته‌های عمومی phase1/2/4/6: 3541 اصلی/20061 برگ با Example یک‌باره؛ تمام Testها دقیقاً۲۰ run/pass، Example یک، صفر skip/fail در این JSONها.
- make ci شامل قالب‌بندی/vet/unit/race/coverage/smoke و C++ golden پین‌شده PASS. C++ زنده برای بازنویسی NOT_CHECKED؛ golden یا موفقیت موتور مرجع جای آن نیست.
- مرجع: `4ac9974e6a55fb84804657ee181d6f4ab324aa2f`؛ core tree=`2cc561114dc069080faa920d4e689f3504f09424`. 70 فایل همتای مرجع/کدک تولیدی بایت‌به‌بایت با archive مرجع و source فعلی تطبیق داده شدند. archive SHA256=`692e7bf01815c282f818b17d4a6b66375970b447c551f161b037a6def40b26ac`. فایل تست جدید کدک، تغییر کدک تولیدی نیست.
- دو مصرف‌کنندهٔ public در moduleهای جدا با replace محلی ساخته شدند: مرجع از archive دقیق Git و نامزد از source فعلی. TestMigrationConsumer سازنده/Stop را اجرا و امضاهای ارسال را type-check می‌کند؛ runtime واقعی در `test/phase6/migration_test.go` جداست. استفادهٔ `internal/core` فقط همتای آزمون است و shim یا گزینهٔ مصرف‌کنندهٔ بیرونی نیست.
- باینری‌های زیر شاهد صحت/کامپایل هستند؛ endpoint بار/مولد R5 نیستند. Build ID هر کدام در manifest است.

| باینری | مسیر نسبت به شواهد | SHA256 |
| --- | --- | --- |
| reference-consumer | `reference-consumer/consumer.test` | `a53d9846d4811de2403f287d0319ca41c46aa3c6ede7203d1ef263bb9db70dc3` |
| candidate-consumer | `candidate-consumer/consumer.test` | `63bd6b0a51279bea47f01198df5972f27aa9a87f0a9865e2433ea4c8a6e7167c` |
| candidate-interop | `candidate-interop.test` | `cf32f2aa939efe62215170e0041f63f11f5a8fe290e8eadc49a53626979453a7` |

تمام hashهای source/log/binary، هویت مرجع، نام/تکرار آزمون‌ها و ثبات ورودی‌ها پس از اجرا جداگانه بررسی شدند. source تولیدی کتابخانه، API، پیش‌فرض‌ها و wire در فاز۶ تغییر نکردند. پس از ثبت دروازه فقط مستندات وضعیت و گزارش تکمیل شدند؛ ورودی‌های ساخت ثابت ماندند.

## آماده‌سازی۶۰۲/۶۰۳ و واقعیت محیط

`r5_plan.py` برنامهٔ قبل از اجرا را می‌سازد: P و M برای مرجع/نامزد و T فقط نامزد، سه تعداد نشست و پنج تکرار، درمجموع۷۵شناسه. ترتیب نسخه‌ها بین مرجع/نامزد جابه‌جا و ترتیب نشست‌ها با seed ثبت‌شده می‌چرخد. هر اجرای کوتاه۳۰میلیون نوبت دارد؛ T سقف۱۰۲۴ و رزرو۱۰۳۴ دارد. دو اجرای تکمیلی و دوام با۲۴پنجره جدا هستند. هیچ نتیجهٔ آزمایش از این برنامه ساخته نمی‌شود.

`r5_assess.py` فقط حساب و قواعد حکم را روی **سنجه‌های ورودی** اعمال می‌کند: شکست سلامت مقدم، دادهٔ ناقص نامعین، جمع سه مرحله و عرضهٔ ثانیه‌ها/لغزش انتهایی و تعداد نمونهٔ تأخیر تطبیق، شروط مولد/ساعت و P99±E. رأی پنج تکرار و دوام جداست. پنج تست برنامه و هشت تست داوری synthetic موفق‌اند؛ این۱۳تست سنجش کارایی یا صلاحیت مولد/ثبت‌کننده نیستند. نام قبول ابزار `ACCEPT_SUPPLIED_METRICS` است؛ فیزیک محیط، raw events و ساعت را خودش اثبات نمی‌کند. raw collector/مولد کامل و صلاحیت واقعی همچنان کار باز۶۰۲ است؛ این ابزارها جای endpoint اجرا را نمی‌گیرند.

کنترل اولیهٔ واقعی در `r5-plan/plan-and-admission.json` ثبت شده، SHA256=`4370415ddc280961053a7fda5f401201e980b02d39340899d4e96d61ff8d64e3`. حکم **BLOCKED_ENVIRONMENT**، `qualified_for_D078=false`، `measurement_started=false` و `performance_verdict=NOT_RUN` است.

- میزبان موجود: 6هستهٔ فیزیکی مشاهده‌شده، MemTotal سیستم‌عامل حدود31.14GiB؛ این عدد جای شناسنامهٔ RAM فیزیکی نیست. تخصیص۸هستهٔ فیزیکی و بودجهٔ اختصاصی تأیید نشده است.
- رابط فیزیکی فعال مشاهده‌شده `enp4s0` با۱۰۰۰Mb/s و MTU۱۵۰۰ است. مقادیر۱۰۰۰۰ روی bridge/veth مجازی شاهد لینک اختصاصی۱۰Gb/s نیستند.
- میزبان دوم مشخص نشده و کران خطای ساعت، پوشش نمونهٔ هرثانیه و اختصاصی‌بودن مسیر احراز نشده‌اند. نبود شاهد، E=0 نیست.
- دفتر۷۵اجرا و دوام همگی NOT_RUN هستند. هیچ raw رویداد/clock.csv یا رأی P/M/T به‌جای دادهٔ واقعی جعل نشده است. ماشین تک‌میزبان، container یا تقسیم RTT بر۲ جای D-078 را نمی‌گیرد.

[روش مصوب](../../../design/R5-EVALUATION.fa.md) تغییر نکرده است. پس از تعیین آزمایشگاه، ابزارگذاری/صلاحیت مولد و ثبت‌کننده و ساعت باید کامل و روی همان محیط احراز شود؛ رسیدن آدرس‌ها به‌تنهایی آماده‌بودن کل زنجیره را ثابت نمی‌کند.

## بازتولید۶۰۱ و شواهد

```bash
PATH=/usr/local/go/bin:$PATH GOCACHE=/tmp/neta-go-gocache GOWORK=off GOPROXY=off GOTOOLCHAIN=local GOMAXPROCS=2 python3 -I -B scripts/ci/go-first-phase6.py --output artifacts/go-first-phase6-20261228-local-v4
```

برای تکرار نام تازه بدهید؛ مقصد موجود عمداً بازنویسی نمی‌شود. artifactها ignored و محلی‌اند. archive مرجع بدون تغییر checkout یا ساخت commit/worktree، با git archive خوانده می‌شود. هیچ وابستگی شبکه‌ای برای ساخت دریافت نشد؛ TCP فقط loopback بود. custom-logger فقط build است؛ cluster و restart/reconnect واقعی جدا اجرا شدند.

| مرحله | حکم | SHA256 log |
| --- | --- | --- |
| public-migration | PASS؛ exit=0 | `57a503f53dd14fcfe4ae778087d4c40e1c0e4b90b02ea2f96e07cec698d93b69` |
| race-shuffle | PASS؛ exit=0 | `91af835460a1cd69315a7d57cd5c6b674e6080f75c3386d49b0ac01f2e961032` |
| make-ci | PASS؛ exit=0 | `5324a747c7b35aa1c842dacb96e57b284fa858ee957f69f3916632ea1f9df948` |
| capture-tool-tests | PASS؛ exit=0 | `464e0ee629edf74de09ef21e4232fbcedc26588ff7cc23c470f47fe2da88c255` |
| phase6-capture-tool-tests | PASS؛ exit=0 | `62cfbeb2911bb226088bfb0918eb4b05008ea70b20bce854ee2ca8a564bd37a5` |
| r5-plan-tests | PASS؛ exit=0 | `6273232de4d3ef7acd4ecafa5c86beeeb974f56586b21089a2990b3f72facbe6` |
| r5-assessment-tests | PASS؛ exit=0 | `75ff54e727b57e4bd7b88956ed0c92c4b9a416e6f0976707e8fb54aa385ac0bd` |
| cluster-race | PASS؛ exit=0 | `2c67122e06bad62dc15e876fc45e7a928d8843332ea2e001dafb639f42a659b1` |
| custom-logger-build | PASS؛ exit=0 | `f193e2e72f0272c0be3037fdfece2ce8f8ef886311e4afb1d0166b593de79dea` |
| example-dev-smoke | PASS؛ exit=0 | `77dad719f8f35948cbde5b4ff854680b2981e2799fce7edf68a4717175e1f2e0` |
| reference-consumer-build | PASS؛ exit=0 | `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855` |
| reference-consumer-run | PASS؛ exit=0 | `8739b9345b6a1118ad6d2c5287ebde308bc172f819d44ef49d4f694e0bea9416` |
| candidate-consumer-build | PASS؛ exit=0 | `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855` |
| candidate-consumer-run | PASS؛ exit=0 | `f478bfdf6a91f6422c5a5f44f26184358c02117fbe8b1281d8c56acac5a4a071` |
| candidate-interop-build | PASS؛ exit=0 | `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855` |
| r5-local-admission | PASS؛ exit=0 | `7169a9a290f25a178b7979e661ae192ff63fe17d6ae41ca365c7fe301d7874b4` |

فرمان‌های ثبت‌شده با همان محیط:

```bash
go test -json -count=1 -timeout=90s ./test/phase6
```

```bash
go test -json -race -shuffle=20261228 -count=20 -timeout=300s ./internal/gofirst ./test/phase1 ./test/phase2 ./test/phase4 ./test/phase6
```

```bash
make ci
```

```bash
python3 -I -B scripts/ci/test_go_first_phase1.py
```

```bash
python3 -I -B scripts/ci/test_go_first_phase6.py
```

```bash
python3 -I -B scripts/qualification/test_r5_plan.py
```

```bash
python3 -I -B scripts/qualification/test_r5_assess.py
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

```bash
go -C /home/darvishan/workspace/mine/neta-go/artifacts/go-first-phase6-20261228-local-v4/reference-consumer test -c -buildvcs=false -trimpath -o /home/darvishan/workspace/mine/neta-go/artifacts/go-first-phase6-20261228-local-v4/reference-consumer/consumer.test .
```

```bash
go tool test2json -p reference-consumer /home/darvishan/workspace/mine/neta-go/artifacts/go-first-phase6-20261228-local-v4/reference-consumer/consumer.test -test.v=test2json -test.run=^TestMigrationConsumer$
```

```bash
go -C /home/darvishan/workspace/mine/neta-go/artifacts/go-first-phase6-20261228-local-v4/candidate-consumer test -c -buildvcs=false -trimpath -o /home/darvishan/workspace/mine/neta-go/artifacts/go-first-phase6-20261228-local-v4/candidate-consumer/consumer.test .
```

```bash
go tool test2json -p candidate-consumer /home/darvishan/workspace/mine/neta-go/artifacts/go-first-phase6-20261228-local-v4/candidate-consumer/consumer.test -test.v=test2json -test.run=^TestMigrationConsumer$
```

```bash
go test -c -buildvcs=false -trimpath -o /home/darvishan/workspace/mine/neta-go/artifacts/go-first-phase6-20261228-local-v4/candidate-interop.test ./test/phase6
```

```bash
python3 -I -B scripts/qualification/r5_plan.py --output /home/darvishan/workspace/mine/neta-go/artifacts/go-first-phase6-20261228-local-v4/r5-plan
```

## سابقهٔ گام‌ها و ادامه

ثبت‌های `...-local/`، `...-local-v2/` و `...-local-v3/` موفق بودند و حفظ شدند. پس از تکمیل قواعد داوری و اصلاح شمارش برگ‌های دارای نام slash، ثبت-v4 با کل ورودی نهایی تازه انجام شد. ابزار ثبت اکنون همهٔ اجداد مسیر Test را والد می‌شمارد؛ شش آزمون مستقلِ ابزار، نام‌های slash بدون والد میانی، اجداد صریح/ضمنی، Example و run/pass/skip را می‌سنجند. تعداد run/pass محصول تغییر نکرد. راستی‌آزمای اولیهٔ Build ID در sandbox به ابزار Go دسترسی نداشت؛ در همان سطح اجرای دروازه دوباره بررسی شد. این خطای ابزار، شکست محصول نبود. تست‌ها حذف یا تضعیف نشدند؛ هیچ اجرای قبلی بازنویسی نشد. این گام شکستِ بار R5 یا تکرار برای جایگزینی نتیجهٔ کارایی نیست؛ بار R5 اصلاً اجرا نشده است.

گام بعد: مشخصات و دسترسی A/B و راه ساعت را دریافت و زنجیرهٔ اندازه‌گیری را تکمیل/احراز کنید؛ سپس۷۵اجرای۶۰۲، اجراهای تکمیلی و دوام۶۰۳ طبق D-078 با آرشیو همهٔ نتایج پیش بروند. بعد، گزارش۶۰۴ با نتایج واقعی بازنگری و تصمیم مستقل صاحب پروژه ثبت شود. پیشنهاد فعلی HOLD است؛ اجازهٔ انتشار، PR، کامیت/پوش یا تغییر تگ وجود ندارد. Performance Gate DISABLED می‌ماند. هیچ اجرای پس‌زمینه‌ای از این نوبت باقی نمانده است.

---

## سابقهٔ شروع — وضعیت‌های زیر تاریخی‌اند

# Go-first — فاز۶، ارزیابی و تصمیم مهاجرت (۶۰۱تا۶۰۴)

ثبت شروع:۲۰۲۶-۱۲-۲۸، مجوز§108. **IN_PROGRESS**.

**آغاز فاز۶، ردیف‌های۶۰۱تا۶۰۴ (۲۰۲۶-۱۲-۲۸،§108).** دستور صاحب پروژه برای اجرای همین چهار معیار صادر شد و شامل بار/دوام مصوب۶۰۲/۶۰۳ در محیط واجد شرایط است؛ مجوز قبلیِ جداگانه دیگر مانع اجرا نیست. مبنا HEAD `fc49273a9af043dc98738d407617dc9a6f28fa59` +۲۴۴ورودی پذیرفتهٔ فاز۵ با اثرانگشت `e8186fd1434ae3bc505a257249631389f11d38d5790f0a25d484e61b0a7a4e8e` است که پیش از تغییر دوباره تطبیق داده شد. ۶۰۱و۶۰۴ در حال اجرا؛۶۰۲/۶۰۳ تا تعیین و احراز دو میزبان A/B، لینک اختصاصی۱۰Gb/s و کران ساعت≤۵۰µs مسدودند. محیط فعلی۶هستهٔ فیزیکی و یک لینک فیزیکیِ فعال۱Gb/s دارد؛ virtual bridge/veth شاهد۱۰Gb/s نیست. اطلاعات آزمایشگاه از صاحب پروژه درخواست شده است. [گزارش جاری](NETA_GO_GO_FIRST_PHASE6_2026-12-28.md). همهٔ تغییرات فاز۴و۵ و `.vscode/` محفوظ‌اند؛ Commit/Push/PR/انتشار مجاز/انجام نشده، Performance Gate خاموش است.

۶۰۱ و۶۰۴ مستقل از محیط اندازه‌گیری پیش می‌روند. هیچ نتیجهٔ P/M/T یا دوام ساخته نشده است؛ وضعیت این اجراها NOT_RUN می‌ماند.
