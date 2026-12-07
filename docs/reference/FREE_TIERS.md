# Free Tiers

Which providers offer a usable free tier, what the published limits are, and
how 9RouterX counts them. Every number below is copied from a source and dated;
anything without a public number is marked **unknown (console-only)** rather
than estimated.

**Last verified:** 2026-12-08 against `web/src/lib/freeTierCatalog.ts`
(the dashboard's own catalog) and each provider's linked docs.

## How to read this

- **Free type** is the reset shape: `recurring-daily` / `recurring-monthly`
  (quota returns every day/month), `recurring-credit` (a fixed credit that
  draws down), or `recurring-uncapped` (no published token cap).
- **Card** = whether a payment card is required to reach the free tier.
- **Tokens/month** is the catalog's normalized estimate. Where a vendor caps
  *requests* rather than tokens, the estimate is `requests × a per-request
  token assumption` and is labelled as such — it is an approximation, not a
  vendor figure.
- **Unknown (console-only)** means the provider has a free tier but publishes
  no number; check its console.

## Providers with a published limit

| Provider | Free type | Card | Tokens/month (est.) | Source |
|---|---|---|---|---|
| gemini | recurring-daily | no | 250 req/day × assumption (Flash); 1,000 (Flash-Lite) | ai.google.dev/gemini-api/docs/rate-limits |
| groq | recurring-daily | no | ~1,000 req/day (70B), ~14,400 (8B) | console.groq.com/docs/rate-limits |
| cerebras | recurring-daily | no | ~1M tokens/day (30 RPM / 60k TPM) | cerebras.ai pricing/rate-limit docs |
| mistral | recurring-monthly | no | 1B tokens/month (4 RPM) | docs.mistral.ai deployment types |
| openrouter | recurring-daily | no | 50 req/day (< $10 credit); 1,000 after | openrouter.ai/docs/api-reference/limits |
| cloudflare-ai | recurring-daily | no | 10,000 neurons/day (~80k tokens Llama-class) | developers.cloudflare.com/workers-ai pricing |
| nvidia | recurring-credit | no | 1,000 API credits (18-month validity, one-off) | build.nvidia.com terms/credits |
| huggingface | recurring-credit | no | ~$0.10 credit/month (PRO raises it) | huggingface.co/docs/inference-providers pricing |
| together | recurring-credit | no | tight RPM + signup credit (rotating lineup) | docs.together.ai free-model limits |
| glm | recurring-monthly | no | GLM-4-Flash free, concurrency-limited (no token cap) | open.bigmodel.cn pricing |
| cheapllm | recurring-daily | no | ≥5,000 input + 1,000 output tokens/rolling hour | provider index (source comment) |
| pollinations-direct | recurring-daily | no | 1 pollen/IP/hour (gen.pollinations.ai) | provider index (source comment) |
| kiosapi | recurring-daily | no | 50 shared free requests/day | provider source (source comment) |
| iteracompute | recurring-monthly | no | 30M tokens/month, 160k TPM, reset 1st 00:00 UTC | provider source (source comment) |
| outcrawl | recurring-monthly | no | 1,000 search/fetch credits/month | provider source (source comment) |

> Figures marked "assumption" derive tokens from a request cap; treat them as
> order-of-magnitude, not vendor guarantees. Always re-check the vendor's own
> rate-limit page before relying on a number.

## Free tier, no published number (unknown → console-only)

These providers appear in the free catalog but publish no token quota, so the
table records **unknown (console-only)** instead of a made-up figure:

agnes, antigravity, api-airforce, baidu, bazaarlink, blackbox, bluesminds,
cohere, deepseek, fireworks, fish-audio, glm-cn, hyperbolic, kilo-gateway,
kiro, llm7, meta-llama, morph, nebius, nous, ollama, opencode, opencode-zen,
plugsky, powertokens, qoder, radeon, sambanova, sensenova, silvr, tencent,
tokenharbor, tokenrouter, freepi.

## How the numbers are produced

1. `FreeCatalogEntries()` (`internal/providers/freemodels.go`) lists every
   active free model row as `{provider, model, regime}`.
2. `go run ./tools/sitegen/freetier -write` appends source-backed rows into
   `web/src/lib/freeTierCatalog.ts` without inventing quota claims; curated
   rows keep their display metadata and `evidence:` comment.
3. `tools/sitegen/freecounts_test.go` pins the totals so the README/llms.txt
   claims cannot drift from the source catalog.

Pool dedupe: the same model reachable through two providers is counted once
per provider in the catalog, but the "free models" headline de-duplicates by
model id across providers.

## Related

- [Free AI Providers and Keyless Models Catalog](../../README.md#free-ai-providers-and-keyless-models-catalog)
- Provider compliance & risk (API-key vs free-tier vs web-cookie lanes).
