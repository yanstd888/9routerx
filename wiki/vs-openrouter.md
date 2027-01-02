---
title: 9RouterX vs OpenRouter
order: 26
section: Under the Hood
---
# 9RouterX (9Router in Go) vs OpenRouter
These are different kinds of thing, and that is the whole comparison.
OpenRouter is a **hosted cloud service** you call over the internet.
9RouterX is **software you run yourself** on your own machine or server.
**Short answer:** pick OpenRouter if you want zero setup and a managed
endpoint; pick 9RouterX if you want to own the gateway, keep keys and prompts
on your own box, and not depend on a third party being up.
## What each one is
- **OpenRouter** is a hosted API service: one endpoint, hundreds of models,
  it handles routing and billing for you. You do not self-host it.
- **9RouterX** is a self-hosted gateway: you run the binary, it routes to
  providers you configure, and your data stays on your machine.
## Feature comparison
| Aspect | 9RouterX | OpenRouter |
|---|---|---|
| Where it runs | Your machine / server (self-hosted) | Their cloud (hosted SaaS) |
| Setup | Install a binary and run it | Sign up, get an API key |
| Data location | Local — prompts and keys stay on your box | Sent to a third party |
| Cost model | Free software; you pay providers directly | They meter and bill usage |
| Providers/models | <!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> registry entries; you bring the keys | Their curated catalog (<!-- GEN:COMP:openrouter:models -->472<!-- /GEN --> model entries listed by its public API) |
| Dashboard | Embedded Svelte 5 | Their web console |
| Free tier | Your own provider free tiers | Their free-model lineup (varies) |
| License | MIT (software) | Proprietary service |
→ Sources: OpenRouter public model API and docs; Last verified: <!-- GEN:COMP:openrouter:checked -->2026-12-15<!-- /GEN -->. Pricing specifics change and
are deliberately not quoted here.
## When NOT to use 9RouterX
- You want a managed endpoint with no install, no server, no maintenance.
- You do not want to manage provider keys yourself.
- You need OpenRouter's specific unified billing.
## When to use 9RouterX
- You want your prompts, keys, and logs to stay local.
- You already have provider accounts or free tiers and want to route across them.
- You want per-key budgets, caching and a dashboard under your own control.
For moving data between local gateways see [Migration](migration.html).
