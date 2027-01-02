---
title: Comparison
order: 22
section: Under the Hood
---

# Comparison

How 9RouterX relates to **9Router** (decolua — the JavaScript project it was ported from) and **OmniRoute** (cheaper-inference). Facts only; where no public benchmark exists the wording is *on paper*. Star counts checked live on <!-- GEN:COMP:9routerx:starsChecked -->2026-12-15<!-- /GEN --> (9Router <!-- GEN:COMP:9router:stars -->33,472<!-- /GEN --> · OmniRoute <!-- GEN:COMP:omniroute:stars -->94,290<!-- /GEN --> · 9RouterX <!-- GEN:COMP:9routerx:stars -->374<!-- /GEN -->) and move constantly — judge by the feature rows.

## At a glance

| Metric | 9RouterX | 9Router (decolua) | OmniRoute (cheaper-inference) |
|---|---|---|---|
| Runtime | Single native Go binary + embedded Svelte 5 dashboard | JavaScript / Node.js + Next.js | TypeScript / Node.js |
| Install | One binary (~58 MB linux-amd64, v1.14.0), zero runtime deps | `npm i -g 9router` (6 deps, needs Node) | npm (~105 deps) / Docker / pnpm |
| Providers | <!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> built-in entries (<!-- GEN:PROVIDERCOUNT apikey -->324<!-- /GEN --> API category · <!-- GEN:PROVIDERCOUNT oauth -->41<!-- /GEN --> OAuth category · <!-- GEN:PROVIDERCOUNT freeAll -->37<!-- /GEN --> free · <!-- GEN:PROVIDERCOUNT webCookie -->14<!-- /GEN --> cookie; categories are not authentication-flow counts) | <!-- GEN:COMP:9router:providers -->40+<!-- /GEN --> | <!-- GEN:COMP:omniroute:providers -->516<!-- /GEN --> (<!-- GEN:COMP:omniroute:freeProviders -->78<!-- /GEN --> free) |
| Free models | <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> across <!-- GEN:PROVIDERCOUNT freeProviders -->37<!-- /GEN --> providers (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> keyless) | <!-- GEN:COMP:9router:models -->100+<!-- /GEN --> | <!-- GEN:COMP:omniroute:freeModels -->304<!-- /GEN --> free models, <!-- GEN:COMP:omniroute:freeTokensPerMonth -->~11.8B<!-- /GEN --> free tokens/mo |
| Dashboard | Svelte 5 + Vite + Tailwind 4, embedded (1 dashboard dep) | Next.js React app | Desktop / PWA |
| Database | Embedded SQLite, drop-in schema-compatible | Same SQLite schema | SQLite |
| Usage under heavy traffic | Measured 2027-01-01 (see below): stream ITL p50 5.21 ms, limiter ~18.3k ops/s, 1 MB body parse 20.55 ms | *On paper:* Node.js event loop; depends on Node version and warm-up | *On paper:* Node.js, same caveats |

See [Providers](providers.html) for actual authentication support, [Combos](combos.html)
for strategy/budget boundaries, and [Security](security.html) for masking and
transport limits. Catalog size does not guarantee live upstream availability.

## What 9RouterX adds over 9Router

9RouterX is a Go port of 9Router with its own layer on top: full per-key governance (daily USD cutoffs, request limits, IP whitelists, PII masking) where upstream has basic key auth; a semantic cache + prompt cache layer where upstream passes through; the Token Saver suite (20–40% RTK compression, 50+ per-tool filters, GCF headroom, tool-call repair); a catalog of <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> free models across <!-- GEN:PROVIDERCOUNT freeProviders -->37<!-- /GEN --> providers (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> keyless); and MCP, A2A, TLS stealth, MITM inspector, webhooks, Telegram bot and Vault modules. Both share the same SQLite schema — a 9Router database drops straight in (see [Parity](parity)).

## Where OmniRoute is bigger

OmniRoute's catalog is larger, stated plainly: <!-- GEN:COMP:omniroute:providers -->516<!-- /GEN --> providers (<!-- GEN:COMP:omniroute:freeProviders -->78<!-- /GEN --> free), <!-- GEN:COMP:omniroute:freeModels -->304<!-- /GEN --> free models, a pooled <!-- GEN:COMP:omniroute:freeTokensPerMonth -->~11.8B<!-- /GEN --> free tokens/month allowance, <!-- GEN:COMP:omniroute:routingStrategies -->22<!-- /GEN --> routing strategies and quota-aware fallback. That breadth is their strength. 9RouterX's difference is shape: one Go binary with zero runtime dependencies, light enough for small self-hosted machines, deeper per-key financial governance, and the Svelte 5 dashboard embedded in the same binary. Pick by what you host.

## Go + Svelte vs a Node stack

Measured against the legacy Next.js path (2026-12-08 run, `hey`, mock OpenAI-compatible upstream with 5 ms simulated latency, SQLite WAL; 9RouterX v1.8.0, historical): 9RouterX peaked at **5,920 RPS non-stream** (505 on Next.js, 11.7x) and **5,437 RPS stream** (429, 12.6x), at **42.5 MB RSS vs 270.9 MB**. The current linux-amd64 binary (v1.14.0) is 58.3 MB. These are mock-upstream numbers under `hey`, not your production traffic shape — measure on your workload. The 2027-01-01 in-process audit is on [Gateway benchmark](benchmark.html); full legacy method and per-concurrency tables: [benchmark/RESULTS.md](https://github.com/yanstd888/9routerx/blob/main/benchmark/RESULTS.md).

Beyond throughput, a Go binary distributes as one file per platform (linux x64/arm64, macOS x64/arm64, Windows x64) instead of `npm install` with a runtime and `node_modules`; it serves the first request right after boot instead of warming up a runtime; and `9routerx update` swaps a single file instead of a package-manager update plus restart.

Comparisons with other gateways: [LiteLLM](vs-litellm.html) · [OpenRouter](vs-openrouter.html).
