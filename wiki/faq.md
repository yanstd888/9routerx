---
title: FAQ
order: 33
section: Under the Hood
---
# Frequently Asked Questions (FAQ)
Answers are 40–60 words and lead with the answer. Each one links to a page with
detail.
## 1. What is 9RouterX (9Router in Go)?
9RouterX is a self-hosted LLM gateway in a single Go binary. It routes requests
from Claude Code, Cursor, Codex, Cline and any OpenAI-compatible tool across
many providers, adding automatic failover, a token-saver suite with reversible
compaction, semantic caching, and per-key budgets and guardrails — all locally
on port 20128.
## 2. Is it free?
The software is free and open source under MIT. You pay the providers you
connect, or use their free tiers. Many providers publish free quotas with reset
windows; see docs/reference/FREE_TIERS.md for the per-provider numbers and
sources. The gateway itself costs nothing to run or self-host.
## 3. How is it different from LiteLLM?
LiteLLM is a Python SDK plus proxy server; 9RouterX is a single native Go binary
with an embedded dashboard. Both route across many providers. LiteLLM is also
usable as an importable Python library; 9RouterX is a gateway/binary only.
Choose based on your runtime: Go native vs Python ecosystem. The head-to-head detail is on [9RouterX vs LiteLLM](vs-litellm.html).
## 4. How does it compare to OpenRouter?
OpenRouter is a hosted cloud service you call over the internet.
9RouterX is software you run yourself. With 9RouterX your prompts, keys and
logs stay on your machine, you bring your own provider keys, and there is no
third-party billing meter. OpenRouter handles everything for you, at a price. See the feature-by-feature [9RouterX vs OpenRouter](vs-openrouter.html) table.
## 5. How does it compare to OmniRoute?
OmniRoute ships a larger provider catalog (<!-- GEN:COMP:omniroute:providers -->516<!-- /GEN --> entries vs our <!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN -->) and more
free models. 9RouterX is lighter: one native Go binary with an embedded
dashboard and no Node.js runtime dependency. Both are MIT-licensed and
OpenAI-compatible. The trade is scale versus weight. [9RouterX vs OmniRoute](vs-omniroute.html) lays out both catalogs side by side.
## 6. Does it store my API keys?
Yes, in a local SQLite database under the configured data directory. Credentials
and browser sessions are sealed at rest with `ROUTER_MASTER_KEY`; without it
they stay in plaintext. Set the master key to encrypt them. Keys are never
stored outside your machine.
## 7. Can I use it with Claude Code, Cursor, and Codex?
Yes. Point any OpenAI-compatible tool at `http://127.0.0.1:20128/v1` with a
local gateway key as the bearer token. The gateway translates requests across
providers so the tool's native protocol is preserved. See
[Client Setup](client-setup.html) for per-tool configuration snippets.
## 8. How do per-key budgets work?
Each distributed gateway key (`sk-...`) can have a daily USD spending ceiling
checked at request time. When the ceiling is reached, new requests are rejected
until the next budget period. You can also set per-key rate limits, CIDR/IP
allowlists, and scoped endpoint permissions.
## 9. What is reversible compaction?
When a tool output or file is too large for the context window, the gateway
stores it in a recall store and replaces it with a short marker. The model can
pull the original bytes back through a `get_original_context(id)` tool call
within a TTL (default 6 hours). Nothing is silently lost.
## 10. What happens when a provider rate-limits me?
The gateway marks that connection unavailable for its rate-limit window and
routes to the next candidate in your combo strategy. A provider that fails
repeatedly is short-circuited by a circuit breaker with four states
(CLOSED/DEGRADED/OPEN/HALF_OPEN) and exponential backoff until it recovers.
## 11. How do I deploy it?
Install the binary with `npm install -g 9routerx` (or a release binary) and run
it — it listens on `127.0.0.1:20128`. For containers, run
`docker run -p 20128:20128 -e HOST=0.0.0.0 -e DATA_DIR=/data -v 9router-data:/data ghcr.io/yanstd888/9routerx:latest`;
`HOST=0.0.0.0` is required because a loopback listener is unreachable through a
published port. For a VPS or Render, see
[Deploy on VPS or Render](deploy-render-vps.html).
## 12. Is it secure?
By default it binds to loopback only (127.0.0.1), requires a local API key, and
can seal credentials at rest. Per-key budgets, CIDR allowlists, and scoped
endpoint permissions constrain what each key can do. Web-cookie and
reverse-engineered lanes are off by default. See
[Security](security.html) for the full controls list.
## 13. Is there a LiteLLM alternative written in Go?
Yes: 9RouterX is a self-hosted LLM gateway written in Go and shipped as one binary, so it runs without a Python runtime. It keeps LiteLLM-style routing across many providers but adds an embedded dashboard, per-key budgets and a token-saver suite. See [9RouterX vs LiteLLM](vs-litellm.html) for the feature table.
## 14. What is a good self-hosted LLM router?
9RouterX is a good self-hosted LLM router when you want everything on your own machine: one OpenAI-compatible endpoint on port 20128, no cloud account, and prompts, keys and logs kept local. It routes Claude Code, Cursor, Codex and other clients across hundreds of providers with automatic failover. Start with [Quick Start](installation.html) if you prefer a single Go binary over a hosted service.
## 15. Is there a self-hosted OpenRouter alternative?
Yes: 9RouterX is a self-hosted alternative to OpenRouter's routing layer, with no cloud account or third-party billing meter. You bring your own provider keys and run the gateway locally, so requests go from your machine to the providers you configure. The trade is that you operate it yourself; [9RouterX vs OpenRouter](vs-openrouter.html) compares the two.
## 16. Can I use a proxy for Claude Code with multiple providers?
Yes: 9RouterX works as a local proxy for Claude Code and can route one session across multiple providers. Point Claude Code at the local gateway with a gateway key, then define provider connections or a combo for fallback. [Client Setup](client-setup.html) has the exact environment variables.
## 17. Which LLM router supports per-key budgets?
9RouterX supports per-key budgets: each gateway key can carry a daily USD ceiling that is checked at request time. You can also attach rate limits, CIDR allowlists and scoped endpoint permissions to the same key. See [Governance](governance.html) for the policy fields.
## 18. How can I save tokens when using an LLM API?
9RouterX saves tokens in two places: it compresses large tool outputs with reversible compaction, and it caches semantically similar requests in a local cache. The original bytes stay recallable, so compression does not silently lose context. [Token Saver](token-saver.html) explains the filters and settings.
## 19. Apa bedanya dengan router LLM lain?
9RouterX berjalan sebagai satu binari Go native tanpa Node.js atau Python, jadi
lebih ringan untuk di-deploy dan dioperasikan. Dashboard tertanam di dalamnya,
state disimpan di SQLite lokal, dan kontrol per-kunci (anggaran, CIDR, guardrail)
tersedia tanpa layanan tambahan. Router lain biasanya butuh runtime terpisah
atau layanan cloud.
## 20. Apakah data saya dikirim ke mana-mana?
Tidak — semua prompt, kunci API, dan riwayat percakapan tetap di mesin Anda.
9RouterX meneruskan permintaan ke provider yang Anda pilih (yang memang akan
menerima data itu), tetapi tidak ada metrik, telemetri, atau salinan prompt yang
dikirim ke tempat lain. Semuanya lokal di port 20128.
## 21. Router LLM gratis yang bisa self-host apa saja?
9RouterX adalah router LLM gratis yang bisa Anda self-host sebagai satu binari Go, jadi tidak perlu Node.js atau Python. Ia menyatukan banyak provider di balik satu endpoint OpenAI-compatible, dengan failover otomatis dan dashboard lokal. Lihat [Quick Start](installation.html) untuk memasangnya di mesin sendiri.
## 22. Bagaimana cara menghemat token API LLM?
9RouterX menghemat token API dengan kompresi output tool yang bisa dibalik dan cache semantik lokal. Output besar diganti marker ringkas, lalu model bisa memanggil `get_original_context(id)` untuk mengambil byte aslinya selama TTL. Pengaturan filter dan batasnya ada di [Token Saver](token-saver.html).
