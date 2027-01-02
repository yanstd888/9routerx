# 9RouterX — موجّه ذكاء اصطناعي مجاني وموفّر للرموز (ملف تنفيذي واحد)

**بوابة ذكاء اصطناعي محلية عالية الأداء وموجّه LLM متوافق مع OpenAI/Anthropic، مُجمَّع في ملف Go تنفيذي واحد.**

> هذه هي الترجمة العربية لـ[README الرئيسي](../../../README.md). يبقى المستند الرئيسي باللغة الإنجليزية؛ وهذه الصفحة لراحة القرّاء الناطقين بالعربية. عند وجود أي اختلاف، يكون README الإنجليزي هو المرجع.

## ملخص

9RouterX بديل **ذاتي الاستضافة** عن 9Router وLiteLLM — ملف Go تنفيذي أصلي واحد تملكه أنت: حوكمة مالية لكل مفتاح، وذاكرة تخزين مؤقت دلالية، و<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> نموذجًا مجانيًا (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> منها دون مفتاح) يعمل محليًا على المنفذ `20128`.

- يقلّل استهلاك رموز مخرجات الأدوات بنسبة **20–40%**.
- يؤتمت التحويل الاحتياطي على مستويات (**اشتراك ← اقتصادي ← مجاني**).
- يوجّه الطلبات إلى **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> مدخل مزوّد ذكاء اصطناعي** و**<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> نموذجًا مجانيًا** دون عبء بيئة تشغيل Node.js.

## البدء السريع

ثبّت 9RouterX، وأنشئ مفتاح API لبوابتك المحلية من لوحة التحكم على المنفذ `20128`، وأرسل أول طلب إكمال في 3 خطوات.

### 1. تثبيت 9RouterX

> **هل تنتقل من 9Router؟** تُحفظ بيانات SQLite الحالية تلقائيًا. نفّذ `9routerx service take-over` لاستبدال عملية البوابة السابقة وخدمة التشغيل التلقائي في النظام بخطوة واحدة.

**الخيار A — عبر npm (موصى به على Linux وmacOS وWindows؛ يتطلب Node.js >= 18 لتثبيت الغلاف فقط):**

```bash
npm install -g 9routerx
```

**الخيار B — عبر سكربت التثبيت الرسمي (Linux / macOS / Windows):**

```bash
# Linux & macOS
curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/yanstd888/9routerx/main/install.ps1 | iex
```

**الخيار C — ملف تنفيذي مستقل جاهز للاستخدام:**

نزّل `9routerx-linux-amd64` أو `9routerx-linux-arm64` أو `9routerx-darwin-amd64` أو `9routerx-darwin-arm64` أو `9routerx-windows-amd64.exe` من [GitHub Releases](https://github.com/yanstd888/9routerx/releases). هذه ملفات تنفيذية مباشرة، لا أرشيفات مضغوطة؛ تحقّق منها بواسطة `SHA256SUMS.txt`.

### 2. التشغيل وإنشاء مفتاح API

```bash
9routerx
# Dashboard: http://localhost:20128 (initial password: 123456 — change it in Settings → Profile)
# Continue: Settings → API Keys → Create Key → copy your key (sk-...)
```

- **تسجيل الدخول الأول:** يستخدم الوصول الأول كلمة مرور التوافق `123456`. غيّرها فورًا من **Settings → Profile**.
- **ملاحظة عن مصادقة البوابة:** يتحقق `RequireApiKey` من مفاتيح العميل مقابل قاعدة بيانات SQLite المحلية (`0 keys configured = 401 Authentication required`). أنشئ دائمًا مفتاح API واحدًا على الأقل للبوابة (`sk-...`) من **Settings → API Keys** قبل إرسال أي طلب.

### 3. إرسال أول طلب (OpenCode دون مفتاح، دون تسجيل دخول لدى المزوّد)

بعد إنشاء مفتاح البوابة المحلي (`sk-YOUR-KEY`)، جرّبه مباشرة مع `oc/big-pickle` من OpenCode Free دون أي تسجيل دخول لدى مزوّد خارجي.

```bash
curl http://127.0.0.1:20128/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-YOUR-KEY" \
  -d '{
    "model": "oc/big-pickle",
    "messages": [
      {"role": "user", "content": "Verify the local 9RouterX gateway on port 20128 in one sentence."}
    ]
  }'
```

## اتصالات المزوّدين (Providers)

افتح لوحة التحكم على `http://localhost:20128`، وادخل إلى **Providers**، وأضف اتصالًا لكل مزوّد تستخدمه:

- **مفتاح API:** الصق مفتاح المزوّد (OpenAI وDeepSeek وGroq وغيرها).
- **OAuth / اشتراك:** سجّل الدخول عبر تدفق OAuth الخاص بالمزوّد (Antigravity وClaude وغيرهما) مرة واحدة.
- **دون مفتاح (keyless):** يمكن استخدام بعض النماذج المجانية دون أي مفتاح.

لكل اتصال أولوية وحالة تفعيل. يستخدم 9RouterX هذا الترتيب لاختيار الحساب عند طلب نموذج ما.

## Combo (التحويل الاحتياطي على مستويات)

**Combo** سلسلة نماذج تُجرَّب بالترتيب عند فشل النموذج الرئيسي أو نفاد حصته. استراتيجية الاحتياط الافتراضية هي **اشتراك ← اقتصادي ← مجاني**:

1. جرّب نموذج الاشتراك أولًا.
2. إذا نفدت الحصة، انتقل إلى نموذج اقتصادي.
3. إذا استمر الفشل، تابع بنموذج مجاني.

أنشئ combo من لوحة التحكم (**Combos → Create**)، واختر النماذج، ووجّه عميلك إلى اسم الـcombo هذا. إذا فشل نموذج، يجرّب 9RouterX المرشّح التالي تلقائيًا دون حاجة إلى تغيير إعدادات العميل.

## كتالوج مزوّدي الذكاء الاصطناعي المجانيين والنماذج دون مفتاح

يدعم 9RouterX **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> مدخل مزوّد ذكاء اصطناعي** و**<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> نموذجًا مجانيًا** (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> منها دون مفتاح). يمكن استخدام النماذج المجانية دون مفتاح API مدفوع — وهي مفيدة لتجربة البوابة دون تكلفة.

افتح **Free Providers** في لوحة التحكم لعرض الكتالوج الكامل، أو راجع قسم [Free AI Providers and Keyless Models Catalog](../../../README.md#free-ai-providers-and-keyless-models-catalog) في README الإنجليزي.

الكتالوج الكامل لخدمات الذكاء الاصطناعي المجانية في 13 فئة (لا يقتصر على LLM: محادثة وبرمجة وصور وفيديو وصوت وGPU وأرصدة وغيرها)، ويُحدَّث يوميًا، موجود في [awesome-free-ai](https://github.com/yanstd888/awesome-free-ai).

## متغيرات بيئة اختيارية

تتحكم متغيرات البيئة (env) في بعض السلوكيات. كلها **معطّلة افتراضيًا (default-OFF)** — فعدم تعريفها يبقي السلوك السابق:

| المتغير | التأثير |
| :--- | :--- |
| `9ROUTERX_MAX_REQUEST_BODY_BYTES` | حد عام بالبايت لجسم طلب JSON (`10MB` افتراضيًا). |
| `9ROUTERX_REQUEST_REDACTION` | يحجب القيم الحساسة (رموز bearer ومفاتيح API) في سجلات تفاصيل الطلب. عدم التعريف = تُحفظ التفاصيل كاملة (افتراضي). |
| `9ROUTERX_RESPONSE_COMPRESSION` | يضغط بـgzip الردود غير المتدفقة. عدم التعريف = دون ضغط (افتراضي). |
| `9ROUTERX_TOOL_CATALOG_SHRINK` | يضغط مصفوفة `tools` في طلبات المحادثة لتقليص الرموز. عدم التعريف = يُرسل الكتالوج كما هو (افتراضي). |

راجع الجدول الكامل في README الإنجليزي.

## توثيق متقدم

- دليل التثبيت والانتقال: [wiki — installation](https://9routerx.yanstd.dev/installation.html)
- README الرئيسي (إنجليزي): [README.md](../../../README.md)
- المساهمة: [CONTRIBUTING.md](../../../CONTRIBUTING.md)

---

**9RouterX — جميع أعمال النقل وتعديلات الشيفرة المصدرية بواسطة [yanstd888](https://github.com/yanstd888/).**
