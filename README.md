<div align="center">

![9RouterX: self-hosted LLM gateway and token saver in one Go binary, with provider, free-model, keyless and MCP tool counts](docs/diagrams/readme-hero.svg)

# 9RouterX — Self-Hosted LLM Gateway and Token Saver in One Go Binary

**9RouterX is a self-hosted LLM gateway and token saver in a single Go binary that routes Claude Code, Cursor and Codex across hundreds of providers with automatic failover.**

**<!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN -->** provider entries · **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN -->** cataloged free models (**<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN -->** keyless) · **<!-- GEN:PROVIDERCOUNT mcpTools -->10<!-- /GEN -->** MCP tools · **<!-- GEN:PROVIDERCOUNT buildTargets -->5<!-- /GEN -->** build targets · MIT

<a href="https://trendshift.io/repositories/348263?utm_source=trendshift-badge&amp;utm_medium=badge&amp;utm_campaign=badge-trendshift-348263" target="_blank" rel="noopener noreferrer"><img src="https://trendshift.io/api/badge/trendshift/repositories/348263/daily?language=Go" alt="yanstd888%2F9routerx | Trendshift" width="250" height="55"/></a> <br>
[![CI](https://github.com/yanstd888/9routerx/actions/workflows/ci.yml/badge.svg)](https://github.com/yanstd888/9routerx/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/yanstd888/9routerx?style=flat-square&logo=github&label=release)](https://github.com/yanstd888/9routerx/releases/latest)
[![npm version](https://img.shields.io/npm/v/9routerx.svg?style=flat-square&logo=npm)](https://www.npmjs.com/package/9routerx)
[![GHCR Container](https://img.shields.io/badge/GHCR-yanstd888%2F9routerx-2496ED?style=flat-square&logo=github&logoColor=white)](https://github.com/yanstd888/9routerx/pkgs/container/9routerx)
[![License: MIT](https://img.shields.io/badge/license-MIT-22c55e?style=flat-square)](LICENSE)
[![Telegram Community](https://img.shields.io/badge/Telegram-%40aiclub__id-26A5E4?style=flat-square&logo=telegram)](https://t.me/aiclub_id)

[Quick Start](#quick-start) • [Clients](#supported-ai-coding-clients) • [Capabilities](#core-capabilities) • [Free Models](#free-ai-providers-and-keyless-models-catalog) • [Comparison](#how-9routerx-compares) • [Deployment](#deployment) • [FAQ](#frequently-asked-questions-faq) • [Docs](#documentation) • [Wiki](https://9routerx.yanstd.dev/)

**Read this README in:** [English](README.md) • [Bahasa Indonesia](docs/i18n/id/README.md) • [Русский](docs/i18n/ru/README.md) • [中文](docs/i18n/zh-CN/README.md) • [日本語](docs/i18n/ja/README.md) • [Español](docs/i18n/es/README.md) • [Português](docs/i18n/pt-BR/README.md) • [Deutsch](docs/i18n/de/README.md) • [Français](docs/i18n/fr/README.md) • [Türkçe](docs/i18n/tr/README.md) • [العربية](docs/i18n/ar/README.md)

<p align="center"><sub>Sponsored</sub></p>
<p align="center"> <a href="https://browser302.com/?ref=9routerx&utm_source=github&utm_campaign=9routerx" rel="sponsored"> <picture> <source media="(prefers-color-scheme: dark)" srcset="https://browser302.com/assets/sponsors/github-sponsor-en-dark.png"> <source media="(prefers-color-scheme: light)" srcset="https://browser302.com/assets/sponsors/github-sponsor-en-light.png"> <img alt="Sponsored by Browser302 x Proxy302 — Cloud Chromium, 32-Tool Remote MCP & 1:1 Dedicated Residential IPs" src="https://browser302.com/assets/sponsors/github-sponsor-en-light.png" width="100%"> </picture> </a> </p>

</div>

## Sponsor Quickstart: Browser302 Cloud Browser

<sub>Sponsored by Browser302 x Proxy302. This section is paid placement, not a technical endorsement by the 9RouterX maintainer.</sub>

If your agent also needs a real browser, Browser302 offers a cloud Chromium workspace with a remote MCP server and dedicated residential IPs through Proxy302. Get an API key at [browser302.com](https://browser302.com/?ref=9routerx&utm_source=github&utm_campaign=9routerx), then connect it to Claude Code as a remote MCP server:

```bash
claude mcp add --transport http browser302 https://app.browser302.com/mcp --header "Authorization: Bearer <redacted>"
```

Or point Playwright/CDP at the cloud browser endpoint:

```text
wss://app.browser302.com/cdp/b302_YOUR_API_KEY/auto?country=US&humanize=guard
```

Replace `YOUR_API_KEY` with your own Browser302 key and keep it out of source control. See the [Browser302 site](https://browser302.com/?ref=9routerx&utm_source=github&utm_campaign=9routerx) for current pricing and terms.

## Built with SubQ Savant
This repo is developed with a coding agent driven by SubQ Savant 1.4. Since December 8, 2026: 9.7B tokens, 99.1K requests, daily peak of 2.2B tokens (Dec 12), and 485 commits merged through the Savant API.

## What is 9RouterX?

9RouterX is an open-source (MIT), self-hosted LLM gateway written in Go. One process serves OpenAI-compatible Chat Completions, Anthropic Messages, the Responses API, embeddings, model catalogs and Ollama-compatible chat on port `20128`, plus an MCP server and opt-in A2A routes. It is built for developers and small teams who run AI coding agents (Claude Code, Codex, Cursor, Cline, OpenCode and others) against more than one provider account. The registry holds <!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> built-in provider entries, and the static free catalog lists <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> free models across <!-- GEN:PROVIDERCOUNT freeProviders -->37<!-- /GEN --> providers, including <!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> keyless models. The Svelte 5 dashboard and the SQLite database are embedded in the same binary.

<img src="docs/demo/9routerx.gif" alt="9RouterX demo: terminal version and status output, provider list, request-log failover, per-key usage charts." width="760" height="428">

9RouterX continues the Go port of [9Router](https://github.com/decolua/9router) and stays compatible with its SQLite data directory. It is an independent project, **not affiliated with 9Router, OpenRouter, LiteLLM or OmniRoute**. You are responsible for each provider's terms of service; use official APIs where they exist.

## Why 9RouterX

- **Rate limits stop long agent runs:** a combo fails over from your subscription accounts to cheap API keys and then to free or keyless models, and a circuit breaker stops traffic to a failing upstream until it recovers.
- **Tool output burns input tokens:** the Token Saver compresses verbose tool results (`git diff`, test logs, `docker logs`) before the model sees them, up to 40% on tool-heavy workloads.
- **Agent keys spend without limits:** every local `sk-...` key can carry a daily USD ceiling, a rate limit, a CIDR allowlist and scoped endpoint permissions.
- **Repeated prompts are billed again:** semantic caching, prompt-cache passthrough and cache-aware sticky routing reuse what the provider already cached.
- **A gateway should not need a stack:** no Node.js, Python, PostgreSQL or Redis. One binary for Linux, macOS and Windows holds the router, the dashboard and the database.

## Quick Start

From zero to the first routed request in about a minute.

**1. Install** with one of:

```bash
npm install -g 9routerx    # npm ships the native binary for your platform
curl -fsSL https://raw.githubusercontent.com/yanstd888/9routerx/main/install.sh | bash    # Linux / macOS
irm https://raw.githubusercontent.com/yanstd888/9routerx/main/install.ps1 | iex           # Windows PowerShell
```

**2. Start** the gateway with `9routerx` and open `http://127.0.0.1:20128`. The first **local** login uses `123456` unless you set `INITIAL_PASSWORD`; change it in **Settings → Profile**. A remote login with the default password is refused until it is changed.

**3. Create a client key** in **Settings → API Keys → Create Key**. With zero keys configured, every API request returns `401`.

**4. Send a request.** `oc/big-pickle` from OpenCode Free needs no upstream login:

```bash
curl http://127.0.0.1:20128/v1/chat/completions \
  -H "Authorization: Bearer sk-YOUR-KEY" \
  -H "Content-Type: application/json" \
  -d '{"model":"oc/big-pickle","messages":[{"role":"user","content":"hello"}]}'
```

Prebuilt binaries for all <!-- GEN:PROVIDERCOUNT buildTargets -->5<!-- /GEN --> build targets, Docker and source builds are covered in [Deployment](#deployment) and the [Installation guide](https://9routerx.yanstd.dev/installation.html).

## Supported AI Coding Clients

9RouterX works with any client that speaks the OpenAI, Anthropic, Responses, Ollama, MCP or A2A protocol. Ready-to-copy settings for each one are in the [client setup guide](https://9routerx.yanstd.dev/client-setup.html).

<table align="center">
<tbody>
<tr><td align="center" width="150"><img src="docs/cli-logos/claude.png" width="60" height="60" alt="Claude Code"/><br/><b>Claude Code</b></td><td align="center" width="150"><img src="docs/cli-logos/codex.png" width="60" height="60" alt="OpenAI Codex CLI"/><br/><b>OpenAI Codex CLI</b></td><td align="center" width="150"><img src="docs/cli-logos/opencode.png" width="60" height="60" alt="OpenCode"/><br/><b>OpenCode</b></td><td align="center" width="150"><img src="docs/cli-logos/cursor.png" width="60" height="60" alt="Cursor"/><br/><b>Cursor</b></td></tr>
<tr><td align="center" width="150"><img src="docs/cli-logos/antigravity.png" width="60" height="60" alt="Antigravity"/><br/><b>Antigravity</b></td><td align="center" width="150"><img src="docs/cli-logos/gemini.png" width="60" height="60" alt="Gemini CLI"/><br/><b>Gemini CLI</b></td><td align="center" width="150"><img src="docs/cli-logos/cline.png" width="60" height="60" alt="Cline"/><br/><b>Cline</b></td><td align="center" width="150"><img src="docs/cli-logos/roo.png" width="60" height="60" alt="Roo Code"/><br/><b>Roo Code</b></td></tr>
<tr><td align="center" width="150"><img src="docs/cli-logos/droid.png" width="60" height="60" alt="Droid"/><br/><b>Droid</b></td><td align="center" width="150"><img src="docs/cli-logos/continue.png" width="60" height="60" alt="Continue"/><br/><b>Continue</b></td><td align="center" width="150"><img src="docs/cli-logos/amp.png" width="60" height="60" alt="Amp"/><br/><b>Amp</b></td><td align="center" width="150"><img src="docs/cli-logos/openclaw.png" width="60" height="60" alt="OpenClaw"/><br/><b>OpenClaw</b></td></tr>
<tr><td align="center" width="150"><img src="web/public/providers/copilot.png" width="60" height="60" alt="GitHub Copilot"/><br/><b>GitHub Copilot</b></td><td align="center" width="150"><img src="web/public/providers/claude.png" width="60" height="60" alt="Claude Cowork"/><br/><b>Claude Cowork</b></td><td align="center" width="150"><img src="web/public/providers/kilocode.png" width="60" height="60" alt="Kilo Code"/><br/><b>Kilo Code</b></td><td align="center" width="150"><img src="web/public/providers/kiro.png" width="60" height="60" alt="Kiro"/><br/><b>Kiro</b></td></tr>
<tr><td align="center" width="150"><img src="web/public/providers/hermes.png" width="60" height="60" alt="Hermes Agent"/><br/><b>Hermes Agent</b></td><td align="center" width="150"><img src="web/public/providers/deepseek-tui.png" width="60" height="60" alt="DeepSeek TUI"/><br/><b>DeepSeek TUI</b></td><td align="center" width="150"><img src="web/public/providers/grok-cli.png" width="60" height="60" alt="Grok Build"/><br/><b>Grok Build</b></td><td align="center" width="150"><img src="web/public/providers/jcode.png" width="60" height="60" alt="jcode"/><br/><b>jcode</b></td></tr>
<tr><td align="center" width="150"><img src="web/public/providers/pi.png" width="60" height="60" alt="Pi"/><br/><b>Pi</b></td><td align="center" width="150"><img src="web/public/providers/omp.png" width="60" height="60" alt="Oh My Pi (omp)"/><br/><b>Oh My Pi (omp)</b></td><td align="center" width="150"><img src="web/public/providers/crush.png" width="60" height="60" alt="Crush"/><br/><b>Crush</b></td><td align="center" width="150"><img src="web/public/providers/forge.png" width="60" height="60" alt="Forge"/><br/><b>Forge</b></td></tr>
<tr><td align="center" width="150"><img src="web/public/providers/smelt.svg" width="60" height="60" alt="Smelt"/><br/><b>Smelt</b></td><td align="center" width="150"><img src="web/public/providers/codewhale.svg" width="60" height="60" alt="CodeWhale"/><br/><b>CodeWhale</b></td><td align="center" width="150"><img src="web/public/providers/qwen.png" width="60" height="60" alt="Qwen Code"/><br/><b>Qwen Code</b></td><td align="center" width="150"><img src="web/public/providers/opendesign.png" width="60" height="60" alt="OpenDesign"/><br/><b>OpenDesign</b></td></tr>
</tbody>
</table>

> **`localhost` vs `127.0.0.1`:** some clients (OpenClaw and certain Node/Go CLIs) resolve `localhost` to IPv6 `::1` first and fail to connect. Use `http://127.0.0.1:20128` when that happens.

### Connect a client

```bash
# Claude Code (Anthropic Messages)
export ANTHROPIC_BASE_URL="http://127.0.0.1:20128"
export ANTHROPIC_API_KEY="sk-YOUR-KEY"

# Codex, OpenCode, OpenClaw and other OpenAI-compatible clients
export OPENAI_BASE_URL="http://127.0.0.1:20128/v1"
export OPENAI_API_KEY="sk-YOUR-KEY"
```

Cline, Cursor and Roo Code take the same base URL (`http://127.0.0.1:20128/v1`) and key in their OpenAI-compatible provider settings. Use a model ID such as `oc/big-pickle` or the name of a combo.

## Core Capabilities

| Capability | What it does | Guide |
| :--- | :--- | :--- |
| Combo routing and failover | Ordered model chains with <!-- GEN:PROVIDERCOUNT comboStrategies -->17<!-- /GEN --> strategy options (fallback, round-robin, sticky TTL, fusion, quota-aware and more), health probes and a circuit breaker | [Combos](https://9routerx.yanstd.dev/combos.html), [Failover](https://9routerx.yanstd.dev/failover-rate-limits.html) |
| Token Saver | RTK tool-output compression, 50+ per-tool filters, GCF headroom, context squeezing and output-style directives | [Token Saver](https://9routerx.yanstd.dev/token-saver.html) |
| Reversible compaction | Parks oversized payloads under a `[9rx-ref:<id>]` marker the model can recall with `get_original_context` | [Reversible Compaction](https://9routerx.yanstd.dev/reversible-compaction.html) |
| Per-key governance | Daily USD cutoffs checked at request start, rate limits, CIDR allowlists, per-key system prompts, plan templates | [Governance](https://9routerx.yanstd.dev/governance.html), [Plans](https://9routerx.yanstd.dev/advanced-features.html) |
| Caching | Semantic cache, prompt-cache passthrough and cache-aware sticky TTL routing | [Usage Analytics](https://9routerx.yanstd.dev/usage-analytics.html), [Combos](https://9routerx.yanstd.dev/combos.html) |
| Security | Loopback bind by default, credential vault, guardrails, SSRF dispatch guard, opt-in PII masking, security log | [Security](https://9routerx.yanstd.dev/security.html) |
| Observability | Request and payload inspector, usage analytics, uptime, webhooks and Telegram alerts | [Usage Analytics](https://9routerx.yanstd.dev/usage-analytics.html) |
| MCP server | <!-- GEN:PROVIDERCOUNT mcpTools -->10<!-- /GEN --> MCP tools over JSON-RPC 2.0 (stdio and `POST /api/mcp`), enabled only when `ROUTERX_MCP_TOKEN` is set | [MCP](https://9routerx.yanstd.dev/mcp.html) |

Cost and account-protection controls ship **off by default** and change nothing until an operator enables them: cache-aware sticky TTL (a combo strategy), windowed-LRU rotation (`ROTATION_WINDOW`), dead-credential auto-prune (`AUTOPRUNE_ENABLED`) and account burn-in protection (`BURNIN_ENABLED`). See [Operations](https://9routerx.yanstd.dev/operations.html#optional-runtime-environment).

## Providers and Models

The <!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> built-in entries fall into these catalog categories (four credential groups plus one sponsored placement). These are catalog groupings, not authentication-flow counts: follow each provider's own credential form.

- **<!-- GEN:PROVIDERCOUNT apikey -->324<!-- /GEN --> API-key entries:** OpenAI, Anthropic, Gemini, DeepSeek, Groq and other API services.
- **<!-- GEN:PROVIDERCOUNT oauth -->41<!-- /GEN --> OAuth-category entries:** browser, device-code, token-import and some API-key forms (for example `muse`), so this is not a count of one-click logins.
- **<!-- GEN:PROVIDERCOUNT freeAll -->37<!-- /GEN --> free-category entries:** <!-- GEN:PROVIDERCOUNT freeTier -->22<!-- /GEN --> `CategoryFreeTier` plus <!-- GEN:PROVIDERCOUNT free -->15<!-- /GEN --> `CategoryFree`. Quotas belong to the upstream service and can change.
- **<!-- GEN:PROVIDERCOUNT webCookie -->14<!-- /GEN --> web-cookie entries:** browser-session lanes that stay off until enabled; see [Security and Privacy](#security-and-privacy).
- **<!-- GEN:PROVIDERCOUNT sponsorship -->1<!-- /GEN --> sponsored placement:** a marked paid slot, never counted as a free-tier or OAuth lane.

Any OpenAI- or Anthropic-compatible server (vLLM, Ollama, llama.cpp, LM Studio, LiteLLM or a private gateway) can be added under **Providers → Add Custom**, with custom headers and per-connection proxy pools. The Providers page also hosts marked sponsored placements; they are never counted as free-tier or OAuth lanes (contact [@yanstd888 on Telegram](https://t.me/yanstd888)). Credential forms per provider: [Providers](https://9routerx.yanstd.dev/providers.html).

## Free AI Providers and Keyless Models Catalog

The built-in catalog lists **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> free models across <!-- GEN:PROVIDERCOUNT freeProviders -->37<!-- /GEN --> providers** (source: `internal/providers/freemodels.go`). **<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> keyless models** need no user-supplied upstream API key: OpenCode and the cataloged Blackbox endpoint need no login, and Antigravity needs a free Google OAuth login once.

Quota regimes: **keyless**; **daily**, **monthly** or **recurring credit** allowances that reset; **uncapped** endpoints that are rate-limited without a lifetime cap; and **one-time credit** granted at sign-up. Per-provider quotas, reset windows and sources: [FREE_TIERS.md](docs/reference/FREE_TIERS.md). For free AI services beyond LLM APIs, see [awesome-free-ai](https://github.com/yanstd888/awesome-free-ai).

### Complete Free Provider Directory (<!-- GEN:PROVIDERCOUNT freeProviders -->37<!-- /GEN --> Providers · <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> Free Models)

<details>
<summary>Show the per-provider table</summary>

| Provider | Free models | Keyless | Quota regime |
| :--- | :---: | :---: | :--- |
| `agnes` | 3 | — | uncapped |
| `antigravity` | 9 | 9 | keyless |
| `api-airforce` | 7 | — | daily |
| `baidu` | 1 | — | uncapped |
| `bazaarlink` | 32 | — | daily |
| `blackbox` | 6 | 6 | keyless |
| `bluesminds` | 22 | — | daily |
| `cerebras` | 2 | — | one-time credit |
| `cloudflare-ai` | 9 | — | daily |
| `cohere` | 6 | — | monthly |
| `deepseek` | 2 | — | one-time credit |
| `fireworks` | 10 | — | one-time credit |
| `fish-audio` | 1 | — | uncapped |
| `gemini` | 4 | — | daily |
| `glm` | 2 | — | uncapped |
| `glm-cn` | 4 | — | one-time credit, uncapped |
| `groq` | 5 | — | daily |
| `huggingface` | 6 | — | monthly |
| `hyperbolic` | 8 | — | one-time credit |
| `kilo-gateway` | 15 | — | uncapped |
| `kiro` | 7 | — | monthly |
| `llm7` | 4 | — | daily |
| `mistral` | 5 | — | monthly |
| `morph` | 2 | — | monthly |
| `nebius` | 1 | — | one-time credit |
| `nous` | 7 | — | daily |
| `nvidia` | 4 | — | recurring credit, uncapped |
| `ollama` | 8 | — | daily |
| `opencode` | 17 | 9 | keyless, uncapped |
| `opencode-zen` | 16 | — | uncapped |
| `openrouter` | 3 | — | daily |
| `qoder` | 9 | — | daily |
| `sambanova` | 5 | — | daily |
| `sensenova` | 1 | — | one-time credit |
| `tencent` | 1 | — | uncapped |
| `tokenharbor` | 2 | — | uncapped |
| `tokenrouter` | 2 | — | uncapped |
| **Total (<!-- GEN:PROVIDERCOUNT freeProviders -->37<!-- /GEN --> providers)** | **<!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN -->** | **<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN -->** | Verified in `freemodels.go` |

</details>

## Token Saver

AI coding agents re-read large amounts of tool output on every turn. The Token Saver rewrites that output in transit, before it reaches the model:

- **RTK compression** (on by default, `RTK_ENABLED`) shortens oversized `tool_result` content. A failed command's output, protected tools and JSON documents are never compressed, so the agent can still read what it needs.
- **50+ per-tool filters** cover `git diff`, `git log`, `grep`, `docker logs`, `npm install`, `go test`, `pytest`, `terraform plan`, `kubectl` and more.
- **GCF headroom and context squeezing** compress tabular output and long histories; **output-style directives** (Caveman, Ponytail, ADHD, Anti-Slop) change how the model writes.
- **Tool-call repair** fixes malformed tool-call JSON from upstream providers in transit.

Savings reach **up to 40% on tool-heavy workloads** and depend on the traffic; the dashboard's compression analytics report the ratio for your own runs. Method and caveats: [Token Saver](https://9routerx.yanstd.dev/token-saver.html) and the [benchmark method page](benchmark/README.md).

## Automatic Failover

![9RouterX request flow: AI coding clients call one endpoint on port 20128; governance, token saver, cache and combo router run in one binary; requests cascade from Subscription to Cheap API to Free/Keyless upstreams](docs/diagrams/request-flow.svg)

When a candidate answers with a rate limit, quota exhaustion or a provider-side error, 9RouterX moves the request to the next candidate in the combo. The usual chain is **Subscription → Cheap → Free**:

1. **Subscription:** connected OAuth accounts or web sessions you already pay for.
2. **Cheap API:** low-cost API keys such as DeepSeek or Groq.
3. **Free or keyless:** models from the free catalog when the first two tiers are exhausted.

A `429` marks that connection unavailable for its rate-limit window, and a per-upstream circuit breaker (`CLOSED → DEGRADED → OPEN → HALF_OPEN`) stops traffic to a failing provider until probes succeed. A client error such as `400` does not trip the breaker. Failover cannot create capacity: when every candidate is limited, the request fails or waits for the earliest reset. Details: [Failover & Rate Limits](https://9routerx.yanstd.dev/failover-rate-limits.html).

## Dashboard and CLI

The dashboard (Svelte 5, Vite, Tailwind 4) is compiled into the binary and served at `http://127.0.0.1:20128`.

- **Token Saver & Compression Analytics:** tokens saved, savings ratio, filter activity and semantic-cache hit rates.
- **Connections & Authentication:** provider connections with their credential forms (API key, OAuth, Kiro JSON import, cookie paste, browser capture), model health and combo building.
- **Per-Key Governance & Custom Usage Ranges:** client keys with budgets and limits, usage charts over `12h`, `14d` or custom ranges, and the request/response payload inspector.

[![Providers view of the 9RouterX dashboard, dark theme](docs/screenshots/providers.png)](https://9routerx.yanstd.dev/screenshots.html)

The full gallery, in dark and light themes at desktop and mobile widths, is on the [Screenshots](https://9routerx.yanstd.dev/screenshots.html) page. The same binary is a service manager:

```bash
9routerx start               # run in the background (DATA_DIR/run/gateway.pid)
9routerx status              # PID and port of the running instance
9routerx logs -n 100         # tail DATA_DIR/run/gateway.log
9routerx restart | stop      # restart or stop the background instance
9routerx update              # self-update; the SHA256 is verified before install
9routerx service take-over   # replace a legacy 9Router service and its autostart
9routerx version             # running version and build metadata
```

On Windows, `9routerx stop` terminates the process without a graceful drain; use **Shutdown** in the dashboard or `9routerx restart` for a drain. Full reference: [CLI](https://9routerx.yanstd.dev/cli.html). A VS Code extension that exposes 9RouterX as a language-model provider is published on [Open VSX](https://open-vsx.org/extension/yanstd888/9routerx) ([source](https://github.com/yanstd888/9routerx-vscode)).

## Performance and Benchmark

The latest in-process audit (2027-01-01, 9RouterX 1.14.0, repeated and crosschecked) found the request and stream path healthy overall: rate-limiter acquire+release at ~18.3k ops/s, stream inter-token latency p50 5.21 ms with 0.40 ms jitter, 1 MB body parse p50 20.55 ms, and warm start 168-213 ms. Two items are BAD: the optional `caveman` token saver at ~0.5 s per 1 MB body (p50 493.00 ms), and stream peek holding the first client byte for 5114.79 ms on a pathological 100 ms-drip upstream (the fast path adds +0.95 ms). Large bodies are the next watch item: 10 MB parse ~170 ms and ~100-120 MB transient heap per 9 MB request. Full ranked table and fix list: [Gateway benchmark](https://9routerx.yanstd.dev/benchmark.html).

The older cross-gateway comparison (2026-12-16, mock upstream, median of 3 runs, non-streaming; 9RouterX 1.8.4, OmniRoute 3.8.55, 9Router 0.6.3) is historical and has not been re-run:

- **9RouterX** started fastest (993 ms versus 4457 ms and 4675 ms) and had the smallest install on disk (54 MB versus 2033 MB and 63 MB).
- **9Router** sustained much higher throughput: 190 req/s at c10 versus 23.4 req/s for 9RouterX.
- **9RouterX** failed 193 of 500 requests at c50 in its default configuration; treat high concurrency as a known limit until a newer run says otherwise.

Full tables, streaming results, hardware and the reproduce command: [Gateway benchmark](https://9routerx.yanstd.dev/benchmark.html).

## How 9RouterX Compares

One line per project; each links to a fact-only comparison page.

- **[vs 9Router](https://9routerx.yanstd.dev/vs-9router.html):** the original Node.js + Next.js gateway (<!-- GEN:COMP:9router:providers -->40+<!-- /GEN --> providers and <!-- GEN:COMP:9router:models -->100+<!-- /GEN --> models per its README). 9RouterX shares its port and SQLite schema and adds per-key governance, the Token Saver and the free catalog.
- **[vs OmniRoute](https://9routerx.yanstd.dev/vs-omniroute.html):** a TypeScript gateway with a larger catalog (<!-- GEN:COMP:omniroute:providers -->516<!-- /GEN --> providers, <!-- GEN:COMP:omniroute:freeModels -->304<!-- /GEN --> free models and <!-- GEN:COMP:omniroute:routingStrategies -->22<!-- /GEN --> routing strategies per its README, checked <!-- GEN:COMP:omniroute:catalogChecked -->2026-12-13<!-- /GEN -->). 9RouterX is one compiled binary with the dashboard embedded.
- **[vs LiteLLM](https://9routerx.yanstd.dev/vs-litellm.html):** a Python SDK and proxy (<!-- GEN:COMP:litellm:providers -->100+<!-- /GEN --> providers per its README). Both have per-key budgets; 9RouterX needs no Python runtime and LiteLLM can run inside your Python code.
- **[vs OpenRouter](https://9routerx.yanstd.dev/vs-openrouter.html):** a hosted service (<!-- GEN:COMP:openrouter:models -->472<!-- /GEN --> model entries in its public API, checked <!-- GEN:COMP:openrouter:checked -->2026-12-15<!-- /GEN -->) that meters and bills usage. 9RouterX runs on your machine, so prompts and keys stay local and you pay providers directly.

Side-by-side matrix: [Comparison](https://9routerx.yanstd.dev/comparison.html).

### When not to use 9RouterX

- You want a managed endpoint with no install or server to run: use a hosted router.
- You need an LLM SDK inside Python application code: LiteLLM's library mode fits better.
- You need sustained high concurrency on the default configuration today: see the benchmark first.
- You need the largest provider catalog: OmniRoute's is bigger.

## Deployment

### Docker

GHCR is the canonical registry (`ghcr.io/yanstd888/9routerx:latest`, multi-arch); Docker Hub (`yanstd88/9routerx:latest`) mirrors the same manifest when the optional mirror is enabled.

```bash
docker run -d --name 9routerx --restart unless-stopped \
  -p 20128:20128 -v ~/.9router:/data \
  -e DATA_DIR=/data -e HOST=0.0.0.0 \
  -e INITIAL_PASSWORD=your-secure-password \
  ghcr.io/yanstd888/9routerx:latest
```

Keep `HOST=0.0.0.0`: when `HOST` is unset the gateway binds `127.0.0.1`, natively and inside the container (the image does not set `HOST`), so a published port would not be reachable. Set `INITIAL_PASSWORD`, because a remote login with the default password is refused. Experimental builds use the `exp` tag and never overwrite `latest`. More: [Docker guide](https://9routerx.yanstd.dev/deploy-docker.html), [Render and VPS](https://9routerx.yanstd.dev/deploy-render-vps.html), [Railway, Render and Unraid templates](docs/launch/deploy-templates.md) (the repository ships `railway.json`), [Operations](https://9routerx.yanstd.dev/operations.html).

### Release binaries and source

Download `9routerx-linux-amd64`, `9routerx-linux-arm64`, `9routerx-darwin-amd64`, `9routerx-darwin-arm64` or `9routerx-windows-amd64.exe` from [GitHub Releases](https://github.com/yanstd888/9routerx/releases) and verify it against `SHA256SUMS.txt`; the assets are executables, not archives. Pre-releases are not picked up by `9routerx update`. To build from source you need Go 1.27 and Bun 1.x; `make build` builds the embedded dashboard and then the binary ([Installation guide](https://9routerx.yanstd.dev/installation.html)).

### Migrating from 9Router

9RouterX listens on the same default port and opens the same `DATA_DIR/db/data.sqlite`, so providers, OAuth connections, combos, client keys and usage history carry over without a migration script.

| Platform | Default `DATA_DIR` |
| :--- | :--- |
| Linux / macOS | `~/.9router` (opens `~/.9router/db/data.sqlite`) |
| Windows | `%APPDATA%\9router` (opens `%APPDATA%\9router\db\data.sqlite`) |
| Docker | mount `~/.9router:/data` and set `DATA_DIR=/data` |

Never run 9Router and 9RouterX against the same SQLite file at once. Stop the old process or run `9routerx service take-over`, and back up `data.sqlite` first. That default directory is shared with **any** other application that uses the same `~/.9router` path (not only legacy 9Router): if a different tool — for example one with a different app version — already stores data there, point 9RouterX at its own directory with `DATA_DIR` (recommended) or open a specific database file with `DB_PATH`. A refusal reading `core schema: database schemaVersion ... is newer than this binary supports` usually means this path conflict with another application, not that the 9RouterX build is old. Guide: [Migration](https://9routerx.yanstd.dev/migration.html). Runtime environment variables are listed in [Operations](https://9routerx.yanstd.dev/operations.html#optional-runtime-environment).

## Security and Privacy

9RouterX binds to loopback `127.0.0.1:20128` by default, so nothing is exposed to the network until you opt in. Client requests are authenticated against local `sk-...` keys stored in SQLite (`RequireApiKey`, `internal/middleware/auth.go`). Provider credentials and browser sessions are sealed at rest when `ROUTER_MASTER_KEY` is set (see below), and prompts, keys and logs stay on your machine except for the calls you route to providers.

**Web-cookie lanes are opt-in and carry risk.** `claude-web` drives claude.ai with a `sessionKey` cookie; it violates [Anthropic's terms of service](https://www.anthropic.com/legal/consumer-terms), is unofficial, can break at any time and treats the cookie as a full-account credential. Enable it only with `CLAUDE_WEB_ENABLED=true` or the dashboard toggle; `CLAUDE_WEB_ENABLED=false` always wins. `musat-web` additionally requires `ENABLE_WEB_EXECUTORS` plus `MUSE_WEB_ENABLED=true` or its toggle. `musat-web` looks for Chrome via `CHROME_PATH`, `PATH` and standard locations, then downloads Chrome for Testing into `<data dir>/browser-runtime/` unless `BROWSER_AUTO_DOWNLOAD=false` ([runtime details](https://9routerx.yanstd.dev/operations.html#browser-runtime-for-web-lanes)). Which lane uses an official API, a published free tier or a browser session: [Provider Compliance & Risk](https://9routerx.yanstd.dev/compliance.html).

## Credential encryption

The "Credential encryption: OFF" banner means provider credentials and browser sessions are stored unencrypted. An absent or invalid `ROUTER_MASTER_KEY` disables sealing.

1. Generate **32 random bytes** on your own machine and encode them with standard padded Base64 (for example, `openssl rand -base64 32`). Keep the result private; never paste it into chat or logs.
2. Set `ROUTER_MASTER_KEY` in the environment of the **gateway process**. On Linux/macOS, use `export ROUTER_MASTER_KEY='<BASE64_VALUE>'`; in PowerShell, use `$env:ROUTER_MASTER_KEY='<BASE64_VALUE>'`. These are placeholders, not usable keys.
3. Persist the value in your protected service/container environment or secret store, then restart the gateway. A shell export does not change an already running service.
4. Check Dashboard → Security → Credential Vault: sealing must show enabled. Keep the same key on later restarts and protect a separate backup of it alongside your database recovery plan.

Do not replace the key casually. Losing it can make sealed credentials unrecoverable. The vault supports re-wrapping and an optional `ROUTER_MASTER_KEY_PREVIOUS`; preserve the old key during a planned rotation and persist the new current key before restarting. Without a usable old key, affected credentials must be re-entered. See [Security](https://9routerx.yanstd.dev/security.html) for the vault boundaries.

## Documentation

The full, searchable documentation lives on the [9RouterX wiki](https://9routerx.yanstd.dev/).

| Topic | Pages |
| :--- | :--- |
| Get started | [Installation](https://9routerx.yanstd.dev/installation.html) · [Client setup](https://9routerx.yanstd.dev/client-setup.html) · [Migration](https://9routerx.yanstd.dev/migration.html) · [FAQ](https://9routerx.yanstd.dev/faq.html) |
| Routing | [Providers](https://9routerx.yanstd.dev/providers.html) · [Free models](https://9routerx.yanstd.dev/free-models.html) · [Combos](https://9routerx.yanstd.dev/combos.html) · [Failover & Rate Limits](https://9routerx.yanstd.dev/failover-rate-limits.html) |
| Cost control | [Token Saver](https://9routerx.yanstd.dev/token-saver.html) · [Reversible Compaction](https://9routerx.yanstd.dev/reversible-compaction.html) · [Governance](https://9routerx.yanstd.dev/governance.html) · [Usage Analytics](https://9routerx.yanstd.dev/usage-analytics.html) |
| Operate | [Dashboard](https://9routerx.yanstd.dev/dashboard.html) · [Settings](https://9routerx.yanstd.dev/settings.html) · [CLI](https://9routerx.yanstd.dev/cli.html) · [Operations](https://9routerx.yanstd.dev/operations.html) · [Docker](https://9routerx.yanstd.dev/deploy-docker.html) |
| Secure | [Security](https://9routerx.yanstd.dev/security.html) · [Compliance](https://9routerx.yanstd.dev/compliance.html) · [Database](https://9routerx.yanstd.dev/database.html) |
| Integrate | [API reference](https://9routerx.yanstd.dev/api.html) · [MCP](https://9routerx.yanstd.dev/mcp.html) · [Advanced features](https://9routerx.yanstd.dev/advanced-features.html) |
| Compare | [Comparison](https://9routerx.yanstd.dev/comparison.html) · [Benchmark](https://9routerx.yanstd.dev/benchmark.html) · [Architecture](https://9routerx.yanstd.dev/architecture.html) · [Upstream parity](https://9routerx.yanstd.dev/parity.html) |

In the repository: [`ARCHITECTURE.md`](ARCHITECTURE.md), [`DATABASE.md`](DATABASE.md), [`SECURITY.md`](SECURITY.md) and [`CHANGELOG.md`](CHANGELOG.md). Work merged since the last release lives in `.changes/` fragments until the next tag; the dashboard's changelog view shows both, and `9routerx version` prints what you are running.

## Frequently Asked Questions (FAQ)

<details>
<summary><strong>What is 9RouterX?</strong></summary>

9RouterX is a free, MIT-licensed LLM gateway that you run yourself as one Go binary on port `20128`. It exposes OpenAI-compatible, Anthropic-compatible, Responses and Ollama-compatible endpoints, routes each request across your provider accounts with automatic failover, compresses tool output to save tokens, and embeds its own dashboard and SQLite database.
</details>

<details>
<summary><strong>Is 9RouterX a LiteLLM alternative written in Go?</strong></summary>

Yes: 9RouterX covers the gateway side of LiteLLM, including OpenAI-compatible routing, per-key budgets, caching and guardrails, in a single Go binary with no Python runtime, PostgreSQL or Redis. LiteLLM remains the better fit when you need its Python SDK inside your own application code. See [9RouterX vs LiteLLM](https://9routerx.yanstd.dev/vs-litellm.html).
</details>

<details>
<summary><strong>Is 9RouterX a self-hosted OpenRouter alternative?</strong></summary>

Yes: 9RouterX is the self-hosted model of the same idea. It runs on your own machine or server and routes to provider accounts and free tiers you connect, so prompts and keys stay local and you pay providers directly. OpenRouter is a hosted service that meters usage and needs no install. See [9RouterX vs OpenRouter](https://9routerx.yanstd.dev/vs-openrouter.html).
</details>

<details>
<summary><strong>How does 9RouterX save tokens?</strong></summary>

9RouterX compresses tool output in transit before the model reads it: RTK compression, 50+ per-tool filters for commands such as `git diff`, `docker logs` and `pytest`, tabular headroom compression and context squeezing. Savings reach up to 40% on tool-heavy workloads and depend on your traffic. Failed-command output and JSON documents are left intact.
</details>

<details>
<summary><strong>Does 9RouterX support per-key budgets?</strong></summary>

Yes: 9RouterX enforces budgets per client key. Every local `sk-...` key can carry a daily USD ceiling checked when each request starts, a request rate limit, a CIDR allowlist, a custom system prompt and scoped endpoint permissions. Reusable plan templates apply the same limits to many keys, which suits CI pipelines, agents and team members. See [Governance](https://9routerx.yanstd.dev/governance.html).
</details>

<details>
<summary><strong>Can I use 9RouterX as a Claude Code proxy with multiple providers?</strong></summary>

Yes: point Claude Code at 9RouterX with `ANTHROPIC_BASE_URL=http://127.0.0.1:20128` and a local `sk-...` key, then choose a model or a combo. 9RouterX translates the Anthropic Messages request for the target provider and fails over to the next candidate when one hits a rate limit. Cursor, Codex, Cline and OpenCode connect the same way.
</details>

<details>
<summary><strong>Is 9RouterX free, and how do the keyless models work?</strong></summary>

9RouterX itself is free MIT software with no usage fees; you pay only the providers you connect. Its catalog lists <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> free models, and <!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> keyless models need no upstream API key: OpenCode and Blackbox need no login, while Antigravity needs one free Google OAuth sign-in. Create a local gateway key first; zero keys means `401`.
</details>

<details>
<summary><strong>What is reversible context compaction in 9RouterX?</strong></summary>

9RouterX can park an oversized tool output or file in a recall store and replace it in the prompt with a short `[9rx-ref:<id>]` marker. The model can fetch the original bytes with a `get_original_context(id)` tool call within the recall window (6 hours by default), so context shrinks without being silently lost. See [Reversible Compaction](https://9routerx.yanstd.dev/reversible-compaction.html).
</details>

<details>
<summary><strong>Can I migrate from 9Router to 9RouterX without losing keys and combos?</strong></summary>

Yes: 9RouterX uses the same default port (`20128`) and the same SQLite schema (`DATA_DIR/db/data.sqlite`). Run `9routerx service take-over`, or stop 9Router and start 9RouterX; providers, OAuth connections, combos, client keys and usage history carry over. Back up `data.sqlite` first and never run both against the same file.
</details>

<details>
<summary><strong>How do I run 9RouterX in Docker?</strong></summary>

9RouterX publishes `ghcr.io/yanstd888/9routerx:latest`. Mount a data volume, set `DATA_DIR=/data`, set `HOST=0.0.0.0` so the published port is reachable (the default bind is `127.0.0.1`), and set `INITIAL_PASSWORD` because a remote login with the default password is refused. The full command is in [Deployment](#deployment).
</details>

<details>
<summary><strong>What is the footer watermark, and can I turn it off or change its text?</strong></summary>

9RouterX appends a small footer watermark to answers on the API-key completion lanes (Chat Completions, Claude Messages and OpenAI Responses, streaming and non-streaming alike) so every answer carries the community signpost. Turns that only call tools or reason carry no answer text and are left untouched. It is **enabled by default** with this text:

```
Support & Join our community :
9RouterX - https://yanstd888.github.io/9routerx/
Telegram - https://t.me/aiclub_id
```

To turn it off or change the text, open **Dashboard → Settings → Response Watermark**: flip **Enable Response Watermark** off to stop injecting the footer, or edit **Footer text** to use your own string (clearing the text also disables the footer). Changes land on the next response. The **Strip provider footers** toggle follows the watermark switch unless you set it explicitly. Disabling the watermark does not change any other behavior; it only stops appending the footer block, which is rendered after a blank line and a `---` rule.
</details>

## Contributing

Issues and pull requests use templates, so pick the right one rather than opening a blank report:

- **Bug report** — something behaves incorrectly. Include a reproduction, `9routerx version`, OS, and the log excerpt around the failure.
- **Feature request** — the problem you cannot solve today, the surface it touches, and whether upstream already has it.
- **Question** — configuration and usage help.

PRs follow the checks CI runs: `go vet ./...`, `go test -count=1 ./...`, `make test-integration`, plus `cd web && bun test` and `make vet-svelte` for anything touching the dashboard. Before writing code, read [`AGENTS.md`](AGENTS.md); provider isolation and the Go/Svelte conventions keep reviews fast. Contributor guide: [Contributing](https://9routerx.yanstd.dev/contributing.html).

## Acknowledgments

| Repository | Contribution to 9RouterX |
|---|---|
| [decolua/9router](https://github.com/decolua/9router) | the original Next.js gateway and dashboard that 9RouterX stays compatible with (same SQLite data dir, no-migration upgrade) |
| [luqman-v1/9router-go](https://github.com/luqman-v1/9router-go) | the Go + Svelte port 9RouterX continues from: gateway core, provider lanes, CLI |
| [caigee-cmd/cli2api](https://github.com/caigee-cmd/cli2api) | FreeMilk account, catalog and chat client adapted from [bdbb1a0b](https://github.com/caigee-cmd/cli2api/tree/bdbb1a0b/internal/providers/freemilk) ([MIT](internal/providers/freemilk/LICENSE)) |
| [keicodex/freemilk-bridge](https://github.com/keicodex/freemilk-bridge) | MIT reference for multi-account pool architecture; 9RouterX uses its existing connection rotation |
| [serenhope/9router](https://github.com/serenhope/9router) | per-key governance, token-saver suite, security log, web executors and dashboard features ported into 9RouterX |
| [cheaper-inference/OmniRoute](https://github.com/cheaper-inference/OmniRoute) | SSRF dispatch guard, PII masking, routing strategies, circuit breaker, multi-target webhooks, Tremor-style data-viz patterns |
| [router-for-me/CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) | Kiro `external_idp` auth JSON importer (`internal/handlers/oauth/kiro_external_idp.go`) |
| [rtk-ai/rtk](https://github.com/rtk-ai/rtk) | the request-side token-compression concept behind the RTK Token Saver |
| [headroomlabs-ai/headroom](https://github.com/headroomlabs-ai/headroom) | GCF/tabular compression concepts in `internal/compression/gcf` and `internal/headroom` |
| [JuliusBrussee/caveman](https://github.com/JuliusBrussee/caveman) | the terse-output style directive (Caveman mode) |
| [DietrichGebert/ponytail](https://github.com/DietrichGebert/ponytail) | the structured-output style directive (Ponytail mode) |
| [ayghri/i-have-adhd](https://github.com/ayghri/i-have-adhd) | the scannable output style (ADHD mode) |
| [miqdadbadjuber/anti-slop](https://github.com/miqdadbadjuber/anti-slop) | antislop injector rules bundled in `internal/tokensaver/antislop` with their original text and attribution |
| [huntabyte/shadcn-svelte](https://github.com/huntabyte/shadcn-svelte) | the dashboard component layer (bits-ui + layerchart) |

The complete three-layer ownership inventory (inherited, ported, original) and the research references studied for the v1.7.0 work are in [ATTRIBUTION.md](ATTRIBUTION.md), and everyone whose commit landed here is credited on the [Owner & Contributors](https://9routerx.yanstd.dev/team.html) page.

## Contributors

9RouterX stands on the work of its maintainers and every contributor whose commit landed here. Thank you.

[![Contributors](https://contrib.rocks/image?repo=yanstd888/9routerx&max=150&columns=15&anon=1)](https://github.com/yanstd888/9routerx/graphs/contributors)

## Star History

[![Star History Chart](https://api.star-history.com/chart?repos=yanstd888/9routerx&type=date&legend=top-left)](https://www.star-history.com/?repos=yanstd888%2F9routerx&type=date&legend=top-left)

## License

MIT License — see [`LICENSE`](https://github.com/yanstd888/9routerx/blob/main/LICENSE).

---

## Attribution

**9RouterX — all source code port and modification by [yanstd888](https://github.com/yanstd888/) — [t.me/aiclub_id](https://t.me/aiclub_id).**

This repository is an independent Go + Svelte port of [9Router](https://github.com/decolua/9router) (MIT); all port and modification work is by Muhammad Dian (yanstd888). Re-hosting this code without the LICENSE copyright notice and this attribution violates the MIT license terms. For the full file-by-file ownership breakdown, see [`ATTRIBUTION.md`](ATTRIBUTION.md).
