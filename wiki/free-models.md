---
title: Free Models
order: 32
section: Under the Hood
---
# Free Models
9RouterX catalogs free models from providers that publish a free tier, and can
also reach some without any upstream API key at all.
**Short answer:** the catalog lists **245 free models across 37 providers**,
including **24 keyless** ones — "keyless" means no upstream API key you supply,
not always no login.
## Keyless vs free
| Term | Meaning |
|---|---|
| **Keyless** | No user-supplied upstream API key. Some still need a one-time login (Antigravity needs Google OAuth once); OpenCode offers zero-login access. |
| **Free (non-keyless)** | Reached with an API key or login you already have, through the provider's free tier. |
## Quota and reset windows
Per-provider free quotas, reset windows and sources are maintained in
[**docs/reference/FREE_TIERS.md**](https://github.com/yanstd888/9routerx/blob/main/docs/reference/FREE_TIERS.md).
That page lists which providers publish a number and which are
console-only.
## How the catalog is counted
`internal/providers/freemodels.go` holds the active free-model rows as
`{provider, model, regime}`. The dashboard catalog and the site's numbers are
derived from it, and a test pins the totals so they cannot drift.
## Related
- [Provider Compliance & Risk](compliance.html) — official API vs free tier vs
  browser-session lanes.
- [Free AI Providers catalog](https://github.com/yanstd888/9routerx#free-ai-providers-and-keyless-models-catalog)
- [Failover & Rate Limits](failover-rate-limits.html) — what happens when a free
  tier is exhausted.
## Limits
- A free tier is not guaranteed capacity. Vendors rotate models and change
  quotas without notice; the compliance page covers what that puts on you.
- A cataloged model may not be live upstream at any given moment.
