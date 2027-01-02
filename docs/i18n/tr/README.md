# 9RouterX — Ücretsiz Yapay Zekâ Yönlendiricisi ve Token Tasarrufu (Tek Binary)

**Tek bir Go binary'si olarak derlenen, OpenAI/Anthropic uyumlu, yüksek performanslı yerel yapay zekâ ağ geçidi ve LLM yönlendiricisi.**

> Bu, [ana README](../../../README.md) dosyasının Türkçe çevirisidir. Ana doküman İngilizce olmaya devam ediyor; bu sayfa Türkçe okuyanların kolaylığı içindir. Farklılık olursa İngilizce README referans alınır.

## Genel Bakış

9RouterX, 9Router ve LiteLLM'e **kendi sunucunuzda barındırdığınız** bir alternatiftir — size ait tek bir yerel Go binary'si: anahtar başına finansal yönetişim, semantik önbellek ve `20128` portunda yerel olarak çalışan <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> ücretsiz model (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> anahtarsız).

- Araç çıktısı token tüketimini **%20–40** azaltır.
- Kademeli yedeklemeyi (failover) otomatikleştirir (**Abonelik → Ucuz → Ücretsiz**).
- Node.js çalışma zamanı yükü olmadan **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> yapay zekâ sağlayıcısına** ve **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> ücretsiz modele** yönlendirir.

## Hızlı Başlangıç

9RouterX'i kurun, `20128` portundaki panelden yerel ağ geçidi API anahtarınızı oluşturun ve 3 adımda ilk completion isteğinizi gönderin.

### 1. 9RouterX'i Kurun

> **9Router'dan mı geçiş yapıyorsunuz?** Mevcut SQLite verileriniz otomatik olarak korunur. Önceki ağ geçidi sürecini ve sistemin otomatik başlatma servisini tek adımda değiştirmek için `9routerx service take-over` komutunu çalıştırın.

**Seçenek A — npm ile (Linux, macOS ve Windows için önerilir; yalnızca wrapper kurulumu için Node.js >= 18 gerekir):**

```bash
npm install -g 9routerx
```

**Seçenek B — Resmî kurulum script'i ile (Linux / macOS / Windows):**

```bash
# Linux & macOS
curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash
```

```powershell
# Windows (PowerShell)
irm https://raw.githubusercontent.com/yanstd888/9routerx/main/install.ps1 | iex
```

**Seçenek C — Kullanıma hazır bağımsız binary:**

`9routerx-linux-amd64`, `9routerx-linux-arm64`, `9routerx-darwin-amd64`, `9routerx-darwin-arm64` veya `9routerx-windows-amd64.exe` dosyasını [GitHub Releases](https://github.com/yanstd888/9routerx/releases) sayfasından indirin. Bunlar sıkıştırılmış arşiv değil, doğrudan çalıştırılabilir dosyalardır; `SHA256SUMS.txt` ile doğrulayın.

### 2. Çalıştırın ve bir API anahtarı oluşturun

```bash
9routerx
# Panel: http://localhost:20128 (Başlangıç şifresi: 123456 — Settings → Profile bölümünden değiştirin)
# Devam: Settings → API Keys → Create Key → anahtarınızı kopyalayın (sk-...)
```

- **İlk giriş:** İlk erişimde uyumluluk şifresi `123456` kullanılır. Hemen **Settings → Profile** bölümünden değiştirin.
- **Ağ geçidi kimlik doğrulama notu:** `RequireApiKey`, istemci anahtarlarını yerel SQLite veritabanınıza karşı doğrular (`0 yapılandırılmış anahtar = 401 Authentication required`). İstek göndermeden önce **Settings → API Keys** bölümünde her zaman en az bir ağ geçidi API anahtarı (`sk-...`) oluşturun.

### 3. İlk isteğinizi gönderin (anahtarsız OpenCode, upstream girişi yok)

Yerel ağ geçidi anahtarınızı (`sk-ANAHTARINIZ`) oluşturduktan sonra, hiçbir upstream girişi olmadan OpenCode Free'nin `oc/big-pickle` modeliyle doğrudan deneyin.

```bash
curl http://127.0.0.1:20128/v1/chat/completions \
  -H "Content-Type: application/json" \
  -H "Authorization: Bearer sk-ANAHTARINIZ" \
  -d '{
    "model": "oc/big-pickle",
    "messages": [
      {"role": "user", "content": "20128 portundaki yerel 9RouterX ağ geçidini tek cümleyle doğrulayın."}
    ]
  }'
```

## Sağlayıcı Bağlantıları (Providers)

Paneli `http://localhost:20128` adresinde açın, **Providers** bölümüne girin ve kullandığınız her sağlayıcı için bir bağlantı ekleyin:

- **API anahtarı (API key):** Sağlayıcınızın anahtarını yapıştırın (OpenAI, DeepSeek, Groq ve diğerleri).
- **OAuth / abonelik:** Sağlayıcının OAuth akışıyla bir kez giriş yapın (Antigravity, Claude ve diğerleri).
- **Anahtarsız (keyless):** Bazı ücretsiz modeller hiçbir anahtar olmadan kullanılabilir.

Her bağlantının bir önceliği ve aktif durumu vardır. 9RouterX, bir model istendiğinde hesabı seçmek için bu sırayı kullanır.

## Combo (Kademeli Yedekleme)

Bir **Combo**, ana model başarısız olduğunda veya kotası dolduğunda sırayla denenen bir model zinciridir. Varsayılan yedekleme stratejisi **Abonelik → Ucuz → Ücretsiz** şeklindedir:

1. Önce abonelik modelinizi dener.
2. Kota dolarsa ucuz bir modele geçer.
3. Hâlâ başarısız olursa ücretsiz bir modelle devam eder.

Panelde bir combo oluşturun (**Combos → Create**), modelleri seçin ve istemcinizi o combo adına yönlendirin. Bir model başarısız olursa 9RouterX, istemci yapılandırmasını değiştirmenize gerek kalmadan otomatik olarak sıradaki adayı dener.

## Ücretsiz Yapay Zekâ Sağlayıcıları ve Anahtarsız Modeller Kataloğu

9RouterX, **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> yapay zekâ sağlayıcısını** ve **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> ücretsiz modeli** destekler (bunların <!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> tanesi anahtarsızdır). Ücretsiz modeller ücretli bir API anahtarı olmadan kullanılabilir — ağ geçidini maliyetsiz denemek için yararlıdır.

Kataloğun tamamını görmek için panelde **Free Providers** bölümünü açın veya İngilizce README'deki [Free AI Providers and Keyless Models Catalog](../../../README.md#free-ai-providers-and-keyless-models-catalog) bölümüne bakın.

13 kategoride ücretsiz yapay zekâ hizmetlerinin tam kataloğu (yalnızca LLM değil: sohbet, kodlama, görsel, video, ses, GPU, krediler ve daha fazlası), günlük güncellenir ve [awesome-free-ai](https://github.com/yanstd888/awesome-free-ai) adresindedir.

## İsteğe Bağlı Ortam Değişkenleri

Bazı davranışlar ortam değişkenleriyle (env) düzenlenir. Hepsi **varsayılan olarak KAPALI**dır — tanımlanmazlarsa önceki davranış korunur:

| Değişken | Etki |
| :--- | :--- |
| `9ROUTERX_MAX_REQUEST_BODY_BYTES` | JSON istek gövdesi için bayt cinsinden genel sınır (varsayılan `10MB`). |
| `9ROUTERX_REQUEST_REDACTION` | İstek ayrıntı günlüklerinde hassas değerleri (bearer token'ları, API anahtarları) maskeler. Tanımlanmazsa tam ayrıntı saklanır (varsayılan). |
| `9ROUTERX_RESPONSE_COMPRESSION` | Streaming olmayan yanıtları gzip ile sıkıştırır. Tanımlanmazsa sıkıştırma yapılmaz (varsayılan). |
| `9ROUTERX_TOOL_CATALOG_SHRINK` | Token'ları azaltmak için sohbet isteklerindeki `tools` dizisini sıkıştırır. Tanımlanmazsa katalog olduğu gibi gönderilir (varsayılan). |

Tablonun tamamı için İngilizce README'ye bakın.

## İleri Düzey Dokümantasyon

- Kurulum ve geçiş kılavuzu: [wiki — installation](https://9routerx.yanstd.dev/installation.html)
- Ana README (İngilizce): [README.md](../../../README.md)
- Katkı: [CONTRIBUTING.md](../../../CONTRIBUTING.md)

---

**9RouterX — tüm port'lar ve kaynak kodu değişiklikleri [yanstd888](https://github.com/yanstd888/) tarafından yapılmıştır.**
