# 9RouterX — Gateway LLM Self-Hosted dan Penghemat Token dalam Satu Binary Go

**9RouterX adalah gateway LLM self-hosted dan penghemat token dalam satu binary Go yang merutekan Claude Code, Cursor, dan Codex ke ratusan penyedia dengan failover otomatis.**

> Ini ringkasan Bahasa Indonesia dari [README utama](../../../README.md). Dokumen utama tetap berbahasa Inggris; bila ada perbedaan, README Inggris adalah acuan.

## Apa itu 9RouterX?

9RouterX adalah gateway LLM open-source (MIT) yang Anda jalankan sendiri, ditulis dalam Go. Satu proses melayani Chat Completions yang kompatibel dengan OpenAI, Anthropic Messages, Responses API, embeddings, katalog model, dan chat yang kompatibel dengan Ollama di port `20128`, ditambah server MCP dan rute A2A opsional. Registri berisi **<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> penyedia AI** bawaan, dan katalog gratis memuat **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> model gratis** (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> di antaranya tanpa kunci). Dashboard Svelte 5 dan database SQLite tertanam di binary yang sama.

9RouterX melanjutkan port Go dari [9Router](https://github.com/decolua/9router) dan tetap kompatibel dengan direktori data SQLite-nya. Proyek ini independen, **tidak berafiliasi dengan 9Router, OpenRouter, LiteLLM, maupun OmniRoute**. Anda bertanggung jawab atas ketentuan layanan setiap penyedia.

## Mengapa 9RouterX

- **Rate limit menghentikan agen di tengah jalan:** combo pindah otomatis dari akun langganan ke kunci API murah lalu ke model gratis atau tanpa kunci, dan circuit breaker menahan trafik ke upstream yang sedang gagal.
- **Output tool memboroskan token input:** Token Saver memampatkan output tool (`git diff`, log tes, `docker logs`) sebelum dibaca model, hingga 40% pada beban kerja yang banyak memakai tool.
- **Kunci agen bisa belanja tanpa batas:** setiap kunci `sk-...` lokal bisa diberi batas USD harian, rate limit, allowlist CIDR, dan izin endpoint.
- **Tanpa tumpukan runtime:** tanpa Node.js, Python, PostgreSQL, atau Redis. Satu binary untuk Linux, macOS, dan Windows.

## Quick Start

**1. Pasang** dengan salah satu perintah:

```bash
npm install -g 9routerx    # npm membawa binary native untuk platform Anda
curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash    # Linux / macOS
irm https://raw.githubusercontent.com/yanstd888/9routerx/main/install.ps1 | iex           # Windows PowerShell
```

**2. Jalankan** gateway dengan `9routerx` lalu buka `http://127.0.0.1:20128`. Login **lokal** pertama memakai `123456` kecuali Anda men-set `INITIAL_PASSWORD`; ubah di **Settings → Profile**. Login jarak jauh dengan kata sandi bawaan ditolak sampai kata sandi diganti.

**3. Buat kunci klien** di **Settings → API Keys → Create Key**. Tanpa kunci sama sekali, setiap request API dijawab `401`.

**4. Kirim request.** `oc/big-pickle` dari OpenCode Free tidak butuh login upstream:

```bash
curl http://127.0.0.1:20128/v1/chat/completions \
  -H "Authorization: Bearer sk-YOUR-KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"oc/big-pickle","messages":[{"role":"user","content":"Verifikasi gateway 9RouterX dalam satu kalimat."}]}'
```

Binary siap pakai untuk <!-- GEN:PROVIDERCOUNT buildTargets -->5<!-- /GEN --> target build tersedia di [GitHub Releases](https://github.com/yanstd888/9routerx/releases); verifikasi dengan `SHA256SUMS.txt`.

## Menghubungkan Klien

```bash
# Claude Code (Anthropic Messages)
export ANTHROPIC_BASE_URL="http://127.0.0.1:20128"
export ANTHROPIC_API_KEY="sk-YOUR-KEY"

# Codex, OpenCode, OpenClaw, dan klien lain yang kompatibel dengan OpenAI
export OPENAI_BASE_URL="http://127.0.0.1:20128/v1"
export OPENAI_API_KEY="sk-YOUR-KEY"
```

Bila klien gagal tersambung lewat `localhost` (sebagian klien mencoba IPv6 `::1` lebih dulu), pakai `http://127.0.0.1:20128`. Pengaturan per klien: [client setup](https://9routerx.yanstd.dev/client-setup.html).

## Penyedia dan Combo (Failover Bertingkat)

Buka **Providers** di dashboard lalu tambahkan koneksi: kunci API, OAuth/langganan, atau model tanpa kunci. **Combo** adalah rantai model yang dicoba berurutan; rantai yang umum adalah **Langganan → Murah → Gratis**. Respons `429` menandai koneksi itu tidak tersedia selama jendela rate limit-nya, dan circuit breaker per upstream menahan trafik sampai probe berhasil. Failover tidak bisa menambah kapasitas: bila semua kandidat terbatas, request gagal atau menunggu reset terdekat. Detail: [Failover & Rate Limits](https://9routerx.yanstd.dev/failover-rate-limits.html).

## Katalog Penyedia AI Gratis & Model Tanpa Kunci

Katalog bawaan memuat **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> model gratis** (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> di antaranya tanpa kunci). OpenCode dan endpoint Blackbox tidak butuh login; Antigravity butuh satu kali login Google OAuth (gratis). Tabel lengkap per penyedia ada di bagian [Free AI Providers and Keyless Models Catalog](../../../README.md#free-ai-providers-and-keyless-models-catalog) di README Inggris.

Katalog layanan AI gratis di luar LLM (chat, coding, gambar, video, audio, GPU, kredit, dan lainnya) ada di [awesome-free-ai](https://github.com/yanstd888/awesome-free-ai).

## Deployment dengan Docker

```bash
docker run -d --name 9routerx --restart unless-stopped \
  -p 20128:20128 -v ~/.9router:/data \
  -e DATA_DIR=/data -e HOST=0.0.0.0 \
  -e INITIAL_PASSWORD=your-secure-password \
  ghcr.io/yanstd888/9routerx:latest
```

`HOST=0.0.0.0` wajib: bila `HOST` tidak di-set, gateway hanya mendengarkan `127.0.0.1`, baik native maupun di dalam container (image tidak men-set `HOST`), sehingga port yang dipublikasikan tidak bisa dijangkau. Pindah dari 9Router? Data SQLite yang sama terbawa otomatis; jalankan `9routerx service take-over` dan jangan jalankan keduanya pada file SQLite yang sama. Variabel lingkungan opsional: [Operations](https://9routerx.yanstd.dev/operations.html#optional-runtime-environment).

## Keamanan

9RouterX mendengarkan loopback `127.0.0.1:20128` secara bawaan. Request klien diautentikasi dengan kunci `sk-...` lokal. Set `ROUTER_MASTER_KEY` (32 byte acak, Base64) agar kredensial penyedia dan sesi browser tersegel; simpan cadangannya, karena kehilangan kunci berarti kredensial harus dimasukkan ulang. Jalur web-cookie (mis. `claude-web`) mati secara bawaan, tidak resmi, dan berisiko terhadap ketentuan layanan penyedia. Lihat [Credential encryption](../../../README.md#credential-encryption) dan [Security](https://9routerx.yanstd.dev/security.html).

## Dokumentasi Lanjutan

- Wiki lengkap: [9routerx.yanstd.dev](https://9routerx.yanstd.dev/) — [instalasi](https://9routerx.yanstd.dev/installation.html), [Token Saver](https://9routerx.yanstd.dev/token-saver.html), [Combos](https://9routerx.yanstd.dev/combos.html), [FAQ](https://9routerx.yanstd.dev/faq.html)
- Panduan singkat: [quickstart.md](quickstart.md)
- README utama (Inggris): [README.md](../../../README.md)
- Kontribusi: [CONTRIBUTING.md](../../../CONTRIBUTING.md)

---

**9RouterX — semua port dan modifikasi kode sumber oleh [yanstd888](https://github.com/yanstd888/).**
