---
title: متغیرهای محیطی
description: متغیرهای محیطی برای Xray Checker
---

## اشتراک

### SUBSCRIPTION_URL

- CLI: `--subscription-url`
- الزامی: بله
- پیش‌فرض: ندارد

آدرس URL، رشته Base64 یا مسیر فایل برای پیکربندی پروکسی. فرمت‌های مختلف پشتیبانی می‌شود:

- آدرس HTTP/HTTPS با محتوای کدگذاری شده Base64
- رشته مستقیم کدگذاری شده Base64
- مسیر فایل محلی با پیشوند `file://`
- مسیر پوشه محلی با پیشوند `folder://`

:::tip[چندین اشتراک]
می‌توانید چندین منبع اشتراک مشخص کنید:
- **CLI**: از فلگ `--subscription-url` چندین بار استفاده کنید
- **متغیر محیطی**: آدرس‌ها را با کاما جدا کنید: `SUBSCRIPTION_URL=url1,url2,url3`

تمام پروکسی‌ها از همه منابع ترکیب شده و با هم نظارت می‌شوند.
:::

### SUBSCRIPTION_UPDATE

- CLI: `--subscription-update`
- الزامی: خیر
- پیش‌فرض: `true`

فعال‌سازی به‌روزرسانی خودکار پیکربندی پروکسی از منبع اشتراک. وقتی فعال باشد، Xray Checker به طور دوره‌ای تغییرات را بررسی و پیکربندی‌ها را به‌روزرسانی می‌کند.

### SUBSCRIPTION_UPDATE_INTERVAL

- CLI: `--subscription-update-interval`
- الزامی: خیر
- پیش‌فرض: `300`

زمان به ثانیه بین بررسی‌های به‌روزرسانی اشتراک. فقط زمانی استفاده می‌شود که `SUBSCRIPTION_UPDATE` فعال باشد.

### SUBSCRIPTION_JSON_FORMAT

- CLI: `--subscription-json-format`
- الزامی: خیر
- پیش‌فرض: `false`

اشتراک را به‌جای لیست لینک پیش‌فرض Base64، به‌صورت یک پیکربندی کامل JSON مربوط به Xray درخواست می‌کند. این گزینه را برای پنل‌هایی که JSON ارائه می‌دهند (مثلاً Remnawave) و برای اشتراک‌هایی که از **متعادل‌کننده‌ها** (balancer) استفاده می‌کنند فعال کنید: هر outbound داخل یک گروه متعادل‌کننده به یک پروکسی که جداگانه بررسی می‌شود بسط داده می‌شود، بنابراین یک نودِ از کارافتاده دیگر پشت گروه پنهان نمی‌ماند. وقتی فعال باشد، درخواست با یک `User-Agent` شبیه به اپلیکیشن ارسال می‌شود (با `SUBSCRIPTION_USER_AGENT` قابل بازنویسی است). [فرمت اشتراک](/fa/configuration/subscription#۶-اشتراک-json-متعادلکنندهها) را ببینید.

### SUBSCRIPTION_USER_AGENT

- CLI: `--subscription-user-agent`
- الزامی: خیر
- پیش‌فرض: ندارد

هدر `User-Agent` ارسالی هنگام دریافت اشتراک را بازنویسی می‌کند. برای پنل‌هایی که بسته به کلاینت محتوای متفاوتی برمی‌گردانند مفید است. وقتی تنظیم نشده باشد، Xray Checker از `Xray-Checker` استفاده می‌کند، یا اگر `SUBSCRIPTION_JSON_FORMAT` فعال باشد از یک عامل (agent) شبیه به اپلیکیشن استفاده می‌کند.

### SUBSCRIPTION_HEADERS

- CLI: `--subscription-header`
- الزامی: خیر
- پیش‌فرض: ندارد

هدرهای HTTP اضافی که با هر درخواست اشتراک ارسال می‌شوند، هرکدام به‌صورت یک جفت `Key: Value`.

- **CLI**: فلگ `--subscription-header` را برای هر هدر تکرار کنید
- **متغیر محیطی**: جفت‌ها را با کاما جدا کنید: `SUBSCRIPTION_HEADERS="X-Token: abc, X-Region: eu"`

### SUBSCRIPTION_STORE_PATH

- CLI: `--subscription-store-path`
- الزامی: خیر
- پیش‌فرض: `subscriptions.json`

مسیر فایل JSON که اشتراک‌های اضافه شده از طریق ربات تلگرام را ذخیره می‌کند.

### SUBSCRIPTION_CACHE_PATH

- CLI: `--subscription-cache-path`
- الزامی: خیر
- پیش‌فرض: `proxy_cache.json`

مسیر فایل JSON برای کش کردن پروکسی‌ها برای راه‌اندازی در حالت آفلاین.

## پروکسی

### PROXY_CHECK_INTERVAL

- CLI: `--proxy-check-interval`
- الزامی: خیر
- پیش‌فرض: `300`

زمان به ثانیه بین بررسی‌های در دسترس بودن پروکسی. هر بررسی تمام پروکسی‌های پیکربندی شده را چک می‌کند.

### PROXY_CHECK_CONCURRENCY

- CLI: `--proxy-check-concurrency`
- الزامی: خیر
- پیش‌فرض: `0` (نامحدود)

بیشینه تعداد پروکسی‌هایی که در یک چرخه به‌صورت موازی بررسی می‌شوند. مقدار `0` (پیش‌فرض) رفتار اصلی را حفظ می‌کند — همه پروکسی‌ها یک‌جا بررسی می‌شوند، بنابراین طول چرخه تقریباً برابر کندترین پروکسی است. یک مقدار مثبت تعداد بررسی‌های هم‌زمان را محدود می‌کند و بار پیک و اتصالات باز را روی اشتراک‌های بزرگ کاهش می‌دهد (پورت‌های محلی ثابتِ هر پروکسی تغییری نمی‌کنند — درخواست‌ها فقط به‌صورت موجی ارسال می‌شوند).

با اعمال محدودیت، بدترین حالت طول چرخه تقریباً `⌈N / concurrency⌉ × PROXY_TIMEOUT` است (N تعداد پروکسی‌ها)، بنابراین `PROXY_CHECK_INTERVAL` را دست‌کم به همین اندازه نگه دارید. اگر یک چرخه از بازه فراتر رود، به‌صورت هشدار ثبت می‌شود و چرخه زمان‌بندی‌شده بعدی رد می‌شود — بررسی‌ها صرفاً کمتر اجرا می‌شوند و روی هم نمی‌افتند.

### PROXY_CHECK_METHOD

- CLI: `--proxy-check-method`
- الزامی: خیر
- پیش‌فرض: `ip`
- مقادیر: `ip`، `status`، `download`

روش مورد استفاده برای تأیید عملکرد پروکسی:

- `ip`: مقایسه آدرس‌های IP با و بدون پروکسی
- `status`: بررسی کد وضعیت HTTP از یک درخواست آزمایشی
- `download`: دانلود یک فایل و بررسی حداقل اندازه دریافتی

### PROXY_IP_CHECK_URL

- CLI: `--proxy-ip-check-url`
- الزامی: خیر
- پیش‌فرض: `https://api.ipify.org?format=text`

آدرس URL مورد استفاده برای تأیید IP وقتی `PROXY_CHECK_METHOD=ip`. باید آدرس IP فعلی را در فرمت متن ساده برگرداند.

### PROXY_STATUS_CHECK_URL

- CLI: `--proxy-status-check-url`
- الزامی: خیر
- پیش‌فرض: `http://cp.cloudflare.com/generate_204`

آدرس URL مورد استفاده برای تأیید وضعیت وقتی `PROXY_CHECK_METHOD=status`. باید کد وضعیت HTTP 204/200 برگرداند.

### PROXY_DOWNLOAD_URL

- CLI: `--proxy-download-url`
- الزامی: خیر
- پیش‌فرض: `https://proof.ovh.net/files/1Mb.dat`

آدرس URL مورد استفاده برای تأیید دانلود وقتی `PROXY_CHECK_METHOD=download`. باید یک فایل قابل دانلود برگرداند.

### PROXY_DOWNLOAD_TIMEOUT

- CLI: `--proxy-download-timeout`
- الزامی: خیر
- پیش‌فرض: `60`

حداکثر زمان به ثانیه برای انتظار تکمیل دانلود هنگام استفاده از `PROXY_CHECK_METHOD=download`.

### PROXY_DOWNLOAD_MIN_SIZE

- CLI: `--proxy-download-min-size`
- الزامی: خیر
- پیش‌فرض: `51200` (۵۰KB)

حداقل تعداد بایت‌هایی که باید دانلود شود تا بررسی موفق در نظر گرفته شود هنگام استفاده از `PROXY_CHECK_METHOD=download`.

### PROXY_TIMEOUT

- CLI: `--proxy-timeout`
- الزامی: خیر
- پیش‌فرض: `30`

حداکثر زمان به ثانیه برای انتظار پاسخ پروکسی در طول بررسی‌ها.

### PROXY_RESOLVE_DOMAINS

- CLI: `--proxy-resolve-domains`
- الزامی: خیر
- پیش‌فرض: `false`

هنگامی که این قابلیت فعال باشد، پیکربندی‌های پروکسی مبتنی بر دامنه به چندین ورودی بسط داده می‌شوند — یکی برای هر آدرس IP استخراج شده. برای مثال، یک پروکسی با آدرس server: mydomain.com، به ازای هر IP که توسط جستجوی DNS برگردانده شود، تکثیر خواهد شد.

این کار به Xray Checker اجازه می‌دهد تا هر نقطه پایانی (Endpoint) شناسایی شده را به صورت جداگانه نظارت کند.

**نکات مهم:**

- این ویژگی تنها زمانی کار می‌کند که دامنه چندین آدرس IP برگرداند. اگر DNS تنها یک IP واحد برگرداند، هیچ بسطی رخ نخواهد داد. توجه داشته باشید که همه ارائه‌دهندگان DNS چندین IP را برنمی‌گردانند؛ برای مثال، DNS آمازون معمولاً تنها یک آدرس IP برمی‌گرداند.

- این ویژگی تنها با پروتکل‌هایی کار می‌کند که گواهی‌ها (Certificates) را در برابر نام دامنه اعتبارسنجی نمی‌کنند. این قابلیت با پروتکل Reality کار می‌کند، اما با پروتکل‌های استاندارد VLESS و Trojan (که در آن‌ها اتصال مستقیماً با نام دامنه برقرار شده و اعتبارسنجی گواهی انجام می‌شود) کار نخواهد کرد.

### SIMULATE_LATENCY

- CLI: `--simulate-latency`
- الزامی: خیر
- پیش‌فرض: `true`

تأخیر اندازه‌گیری شده (TTFB - زمان تا اولین بایت) را به پاسخ‌های نقطه پایانی اضافه می‌کند، برای سیستم‌های نظارتی که می‌توانند تأخیر پاسخ را تفسیر کنند مفید است.

### PROXY_TARGET_URLS

- CLI: `--proxy-target-url`
- الزامی: خیر
- پیش‌فرض: `https://cp.cloudflare.com/generate_204,https://www.gstatic.com/generate_204`

فهرستی از آدرس‌های URL هدف (جدا شده با کاما) برای بررسی در دسترس بودن پروکسی و انجام عیب‌یابی چندمرحله‌ای (`/diag`). درخواست‌های HTTP GET با انتظار کد 204 یا 2xx ارسال می‌شوند.

## رابط وب

### WEB_ENABLED

- CLI: `--web-enabled`
- الزامی: خیر
- پیش‌فرض: `true`

پنل داشبورد وب، فایل‌های استاتیک و نقاط پایانی API وب را فعال می‌کند. با تنظیم روی `false`، رابط کاربری وب و مسیرهای API وب به‌طور کامل غیرفعال می‌شوند. نقاط پایانی `/metrics` و `/health` پرومتئوس عملیاتی باقی می‌مانند (مگر اینکه `METRICS_PORT=0` یا خالی باشد که حالت headless خالص اجرا می‌شود — فقط ربات تلگرام و بررسی‌های دوره‌ای).

### WEB_SHOW_DETAILS

- CLI: `--web-show-details`
- الزامی: خیر
- پیش‌فرض: `false`

آدرس‌های IP و پورت‌های سرور را در رابط وب نمایش می‌دهد. وقتی غیرفعال باشد، فقط نام‌های پروکسی برای حفظ حریم خصوصی نمایش داده می‌شوند.

### WEB_PUBLIC

- CLI: `--web-public`
- الزامی: خیر
- پیش‌فرض: `false`

داشبورد را بدون احراز هویت عمومی می‌کند. وقتی فعال باشد، داشبورد نام اشتراک را به عنوان عنوان نمایش می‌دهد، کنترل‌های مدیریتی و جزئیات فنی (نسخه، پورت‌ها، لینک‌های پیکربندی) را پنهان می‌کند.

:::caution[نیاز به محافظت از متریک‌ها]
این گزینه نیاز به `METRICS_PROTECTED=true` دارد. نقطه پایانی `/metrics` و API همچنان نیاز به احراز هویت خواهند داشت، اما داشبورد اصلی (`/`) و صفحات وضعیت پروکسی فردی (`/config/{id}`) عمومی خواهند بود.
:::

### WEB_TRUSTED_EXTERNAL_AUTH

- CLI: `--web-trusted-external-auth`
- الزامی: خیر
- پیش‌فرض: `false`

اجازه می‌دهد جزئیات سرور (`WEB_SHOW_DETAILS`) در حالت عمومی نمایش داده شوند. به‌طور پیش‌فرض، حالت عمومی آدرس‌ها و پورت‌های سرور را حتی وقتی `WEB_SHOW_DETAILS=true` باشد پنهان می‌کند. این گزینه را تنها زمانی فعال کنید که داشبورد توسط یک **پروکسی احراز هویت خارجی** (مثلاً Authelia، Authentik، Cloudflare Access یا احراز هویت پایه nginx) محافظت می‌شود — با این کار شما تأیید می‌کنید که دسترسی به داشبورد از قبل کنترل شده است، بنابراین نمایش جزئیات امن است.

### WEB_PUBLIC_SHOW_PROTOCOL

- CLI: `--web-public-show-protocol`
- الزامی: خیر
- پیش‌فرض: `false`

نشان پروتکل (VLESS، VMess، Trojan، Shadowsocks، Hysteria2، WireGuard، SOCKS، HTTP) را روی کارت‌های داشبورد در حالت عمومی نمایش می‌دهد. در حالت عادی این نشان همیشه نمایش داده می‌شود. این گزینه فقط روی نشان اثر می‌گذارد — آدرس‌های سرور، پورت‌ها و لینک‌های پیکربندی در حالت عمومی همچنان پنهان می‌مانند.

### WEB_CUSTOM_ASSETS_PATH

- CLI: `--web-custom-assets-path`
- الزامی: خیر
- پیش‌فرض: ندارد

مسیر پوشه حاوی فایل‌های سفارشی برای رابط وب. وقتی تنظیم شود، فایل‌های این پوشه جایگزین فایل‌های پیش‌فرض می‌شوند.

فایل‌های پشتیبانی شده:
- `index.html` — جایگزینی کامل قالب (قالب Go)
- `logo.svg` — لوگوی سفارشی
- `favicon.ico` — فاویکون سفارشی
- `custom.css` — استایل‌های اضافی (به صورت خودکار تزریق می‌شوند)
- هر فایل دیگری — در `/static/{filename}` قابل دسترسی است

برای جزئیات بیشتر [سفارشی‌سازی وب](/fa/configuration/web-customization) را ببینید.

## Xray

### XRAY_START_PORT

- CLI: `--xray-start-port`
- الزامی: خیر
- پیش‌فرض: `10000`

شماره پورت شروع برای پروکسی‌های SOCKS5. هر پروکسی از پورت‌های متوالی با شروع از این عدد استفاده می‌کند.

### XRAY_LOG_LEVEL

- CLI: `--xray-log-level`
- الزامی: خیر
- پیش‌فرض: `none`
- مقادیر: `debug`، `info`، `warning`، `error`، `none`

سطح جزئیات لاگ Xray Core را کنترل می‌کند.

## متریک‌ها

### METRICS_HOST

- CLI: `--metrics-host`
- الزامی: خیر
- پیش‌فرض: `0.0.0.0`

آدرس میزبان برای نقاط پایانی متریک و وضعیت.

### METRICS_PORT

- CLI: `--metrics-port`
- الزامی: خیر
- پیش‌فرض: `2112`

شماره پورت برای سرور HTTP که نقاط پایانی متریک و وضعیت را ارائه می‌دهد.

### METRICS_PROTECTED

- CLI: `--metrics-protected`
- الزامی: خیر
- پیش‌فرض: `false`

احراز هویت پایه را برای نقاط پایانی متریک و وضعیت فعال می‌کند.

### METRICS_USERNAME

- CLI: `--metrics-username`
- الزامی: خیر
- پیش‌فرض: `metricsUser`

نام کاربری برای احراز هویت پایه وقتی `METRICS_PROTECTED=true`.

### METRICS_PASSWORD

- CLI: `--metrics-password`
- الزامی: خیر
- پیش‌فرض: `MetricsVeryHardPassword`

رمز عبور برای احراز هویت پایه وقتی `METRICS_PROTECTED=true`.

### METRICS_INSTANCE

- CLI: `--metrics-instance`
- الزامی: خیر
- پیش‌فرض: ندارد

برچسب نمونه که به تمام متریک‌ها اضافه می‌شود. برای تشخیص چندین نمونه Xray Checker مفید است.

### METRICS_PUSH_URL

- CLI: `--metrics-push-url`
- الزامی: خیر
- پیش‌فرض: ندارد

آدرس URL Prometheus Pushgateway برای ارسال متریک. فرمت: `https://user:pass@host:port`

### METRICS_BASE_PATH

- CLI: `--metrics-base-path`
- الزامی: خیر
- پیش‌فرض: ""

مسیر URL برای متریک‌ها و نظارت میزبان. فرمت: `/vpn/metrics`. صفحه نظارت در `http://localhost:port/metrics-base-path` در دسترس خواهد بود.

## تلگرام (Telegram)

### TELEGRAM_BOT_TOKEN

- CLI: `--telegram-bot-token`
- الزامی: خیر
- پیش‌فرض: ندارد

توکن ربات تلگرام دریافت شده از [@BotFather](https://t.me/BotFather). تنظیم این متغیر ربات تلگرام را فعال می‌کند.

### TELEGRAM_CHAT_IDS

- CLI: `--telegram-chat-id`
- الزامی: بله (اگر `TELEGRAM_BOT_TOKEN` تنظیم شده باشد)
- پیش‌فرض: ندارد

شناسه‌های چت برای دریافت هشدارها و گزارش‌ها: `<chat_id>` یا `<chat_id>:<topic_id>` (برای تاپیک در گروه‌های انجمنی). مقادیر با کاما جدا می‌شوند.

### TELEGRAM_ADMIN_USER_IDS

- CLI: `--telegram-admin-user-id`
- الزامی: خیر
- پیش‌فرض: ندارد

فهرستی از شناسه‌های کاربری عددی تلگرام برای دسترسی به دستورات مدیریتی (`/interval`، `/addsub`، `/delsub`، `/nodeadd`، `/togglehost`، `/checkupdate` و غیره). اگر خالی باشد، همه کاربران در چت‌های مجاز می‌توانند دستورات را اجرا کنند.

### TELEGRAM_NOTIFY_ON_RECOVERY

- CLI: `--telegram-notify-on-recovery`
- الزامی: خیر
- پیش‌فرض: `true`

ارسال پیام هنگام بازگشت پروکسی به حالت آنلاین همراه با پینگ اندازه‌گیری شده.

### TELEGRAM_COMMANDS_ENABLED

- CLI: `--telegram-commands`
- الزامی: خیر
- پیش‌فرض: `true`

فعال‌سازی دستورات تعاملی ربات (`/status`، `/help`، `/start`).

### TELEGRAM_MANAGE_SUBSCRIPTIONS

- CLI: `--telegram-manage-subscriptions`
- الزامی: خیر
- پیش‌فرض: `true`

دستورهای مدیریتی پویا برای اشتراک‌ها (`/subs`، `/addsub`، `/delsub`) را در چت‌های مجاز فعال می‌کند.

### TELEGRAM_ALERT_MODE

- CLI: `--telegram-alert-mode`
- الزامی: خیر
- پیش‌فرض: `clean`
- مقادیر: `clean`، `live`

حالت مدیریت هشدارها: `clean` (اعلان‌های قطعی پس از بازیابی پروکسی به‌طور خودکار حذف می‌شوند) یا `live` (پیام هشدار قطعی به‌صورت درجا ویرایش می‌شود و تایمر زمان از کارافتادگی نمایش داده می‌شود).

### TELEGRAM_RICH_MODE

- CLI: `--telegram-rich-mode`
- الزامی: خیر
- پیش‌فرض: `false`

برای گزارش‌های `/diag` از قالب‌بندی Rich در Bot API تلگرام (رندر جدول + اسپویلرهای جزئیات جمع‌شونده) استفاده می‌کند.

### ALERT_STORE_PATH

- CLI: `--telegram-alert-store-path`
- الزامی: خیر
- پیش‌فرض: `alerts.json`

مسیر فایل JSON برای ذخیره‌سازی پایدار هشدارهای قطعی فعال در طول ری‌استارت کانتینر (از اسپم هشدار پس از ری‌استارت جلوگیری می‌کند).

### STATS_STORE_PATH

- CLI: `--telegram-stats-store-path`
- الزامی: خیر
- پیش‌فرض: `stats.json`

مسیر فایل JSON برای ذخیره‌سازی پایدار تاریخچه قطعی، گزارش حوادث و آمار قابلیت اطمینان (`/stats`).

### BOT_CONFIG_STORE_PATH

- CLI: `--telegram-config-store-path`
- الزامی: خیر
- پیش‌فرض: `bot_config.json`

مسیر فایل JSON برای پیکربندی زمان اجرای ربات (فاصله بررسی، ساعات سکوت، فهرست نودهای غیرفعال).

### TELEGRAM_QUIET_HOURS_ENABLED

- CLI: `--telegram-quiet-hours`
- الزامی: خیر
- پیش‌فرض: `true`

زمان‌بندی ساعات سکوت را فعال می‌کند (اعلان‌های قطعی بدون صدا ارسال می‌شوند).

### TELEGRAM_QUIET_HOURS_START

- CLI: `--telegram-quiet-hours-start`
- الزامی: خیر
- پیش‌فرض: `23:00`

زمان شروع ساعات سکوت در قالب `HH:MM`.

### TELEGRAM_QUIET_HOURS_END

- CLI: `--telegram-quiet-hours-end`
- الزامی: خیر
- پیش‌فرض: `08:00`

زمان پایان ساعات سکوت در قالب `HH:MM`. خلاصه صبحگاهی را فعال می‌کند.

### TELEGRAM_DAY_DIGEST_ENABLED

- CLI: `--telegram-day-digest`
- الزامی: خیر
- پیش‌فرض: `true`

خلاصه‌های وضعیت دوره‌ای در طول روز را فعال می‌کند.

### TELEGRAM_DAY_DIGEST_INTERVAL_HOURS

- CLI: `--telegram-day-digest-interval`
- الزامی: خیر
- پیش‌فرض: `6`

فاصله زمانی به ساعت بین خلاصه‌های وضعیت روزانه.

### TELEGRAM_RELEASE_ALERTS

- CLI: `--telegram-release-alerts`
- الزامی: خیر
- پیش‌فرض: `true`

فعال‌سازی بررسی دوره‌ای و اعلان‌های انتشار نسخه‌های جدید در گیت‌هاب.

### TELEGRAM_RELEASE_CHECK_INTERVAL_HOURS

- CLI: `--telegram-release-interval`
- الزامی: خیر
- پیش‌فرض: `6`

فاصله زمانی به ساعت برای بررسی نسخه‌های جدید گیت‌هاب.

## Check-Host

### CHECKHOST_BG_ENABLED

- CLI: `--checkhost-bg-enabled`
- الزامی: خیر
- پیش‌فرض: `true`

بررسی دوره‌ای در دسترس بودن همه هاست‌های اشتراک از طریق نودهای Check-Host.net را در پس‌زمینه فعال می‌کند.

### CHECKHOST_INTERVAL_HOURS

- CLI: `--checkhost-interval-hours`
- الزامی: خیر
- پیش‌فرض: `1`
- مقادیر: `1`، `2`، `4`، `6`، `12`

فاصله زمانی به ساعت بین بررسی‌های پس‌زمینه Check-Host.

### CHECKHOST_ALERT_ENABLED

- CLI: `--checkhost-alert-enabled`
- الزامی: خیر
- پیش‌فرض: `true`

وقتی یک هاست پروکسی از نودهای بررسی روسی در دسترس نباشد (`RUAvailable == false`)، هشدار تلگرام ارسال می‌کند.

## Cheburcheck (RF Blocking Probing)

### CHEBURCHECK_API_KEY

- CLI: `--cheburcheck-api-key`
- الزامی: خیر
- پیش‌فرض: ندارد

توکن API Cheburcheck (Bearer) برای استریم‌های `/probe` به اسکنرهای روسی (دستور `/cheburcheck` و منوی «Cheburcheck РФ» ربات). در حالت خالی، توکن‌های اختصاصی هر اسکنر از فهرست پیش‌فرض داخلی اسکنرها استفاده می‌شوند.

## نودهای راه دور (Remote Nodes)

### NODES

- CLI: `--node`
- الزامی: خیر (برای سرور اصلی)
- پیش‌فرض: ""

فهرست نودهای مورد اعتماد به فرمت `name|token`.

### NODES_STORE_PATH

- CLI: `--nodes-store-path`
- الزامی: خیر
- پیش‌فرض: `node_subs.json`

فایل JSON برای ذخیره اشتراک‌های مدیریتی تعیین‌شده برای نودهای راه دور از طریق `/nodeaddsub` و `/nodedelsub`. توجه: نودهای ثبت‌شده پویا از طریق `/nodeadd` در کنار این فایل در `nodes.json` ذخیره می‌شوند.

### MASTER_PUBLIC_URL

- CLI: `--master-public-url`
- الزامی: خیر
- پیش‌فرض: ""

URL عمومی نقطه پایانی گزارش سرور اصلی که در دستورالعمل‌های راه‌اندازی `/nodeadd` ربات تلگرام و دستورهای Docker تولیدشده نمایش داده می‌شود. در حالت خالی، سرور اصلی به‌طور خودکار IP عمومی/هاست خود را تشخیص می‌دهد.

### MASTER_STALE_TIMEOUT_SEC

- CLI: `--master-stale-timeout-sec`
- الزامی: خیر
- پیش‌فرض: `0` (محاسبه پویا: `2 * node.IntervalSec + 30s`)

حداکثر زمان به ثانیه برای علامت‌گذاری نود به عنوان غیرفعال/آفلاین در صورت عدم ارسال گزارش.

### REPORT_URL

- CLI: `--report-url`
- الزامی: خیر (برای نود الزامی است)
- پیش‌فرض: ""

آدرس دریافت گزارش در سرور اصلی (مثلاً `https://master.example.com:2112/api/v1/nodes/report`).

### REPORT_TOKEN

- CLI: `--report-token`
- الزامی: بله (اگر `REPORT_URL` تنظیم شده باشد)
- پیش‌فرض: ""

توکن احراز هویت Bearer برای اتصال نود به سرور اصلی.

### ASN_DB_URL

- CLI: `--asn-db-url`
- الزامی: خیر
- پیش‌فرض: `https://download.db-ip.com/free/dbip-asn-lite-2026-08.mmdb.gz`

URL دانلود خودکار پایگاه‌داده mmdb شماره‌های سیستم خودمختار (ASN) در قالب db-ip asn-lite (فشرده با gzip).

## پروکسی خروجی (Outbound Proxy)

### HTTP_PROXY / HTTPS_PROXY / ALL_PROXY

- الزامی: خیر
- پیش‌فرض: ""

تنظیمات پروکسی خروجی HTTP/SOCKS5 برای اتصال به API تلگرام یا بررسی‌های خارجی.

### NO_PROXY

- الزامی: خیر
- پیش‌فرض: `localhost,127.0.0.1`

فهرست آدرس‌ها و رنج‌های IP معاف از پروکسی.

### BOOTSTRAP_PROXY / GEO_PROXY

- الزامی: خیر
- پیش‌فرض: ""

پروکسی اختصاصی برای دانلود اشتراک‌ها و پایگاه‌داده‌های GeoIP/GeoSite از گیت‌هاب در شبکه‌های محدود شده.

## سایر

### LOG_LEVEL

- CLI: `--log-level`
- الزامی: خیر
- پیش‌فرض: `info`
- مقادیر: `debug`، `info`، `warn`، `error`، `none`

سطح جزئیات لاگ برنامه Xray Checker را کنترل می‌کند. توجه: این جدا از `XRAY_LOG_LEVEL` است که لاگ Xray Core را کنترل می‌کند.

### RUN_ONCE

- CLI: `--run-once`
- الزامی: خیر
- پیش‌فرض: `false`

یک چرخه بررسی انجام داده و خارج می‌شود. برای محیط‌های اجرای زمان‌بندی شده مفید است.
