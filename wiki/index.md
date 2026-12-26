---
title: Documentation
order: 1
section: Start here
description: Task-based learning paths through the 9RouterX documentation, from first install to routing, token saving, security and operations.
---

# 9RouterX documentation

9RouterX is a self-hosted LLM gateway and token saver in a single Go binary.
One process serves the proxy APIs on `http://127.0.0.1:20128/v1` and the
embedded dashboard, with no Node.js at runtime. Pick the path that matches what
you are doing; each one is a short reading list, in order.

## Get it running

1. [Installation](installation.html): npm, release binaries, the script
   installer, Docker, and the background service.
2. [Client Setup](client-setup.html): point Claude Code, Codex, Cursor, Cline
   and other tools at the gateway.
3. [Migrating from 9Router](migration.html): reuse an existing 9Router data
   directory as-is.
4. [FAQ](faq.html): short answers to the questions people ask first.

```bash
9routerx
# Dashboard: http://localhost:20128 (initial password: 123456 unless INITIAL_PASSWORD is set)
```

Then open Dashboard → Providers and connect a provider, and create a local
engine API key in Settings → API Keys before pointing your client at
`http://127.0.0.1:20128/v1`. OpenCode Free is cataloged as a no-upstream-login
lane; Kiro still requires a supported credential flow.

## Route requests across providers

1. [Providers](providers.html): <!-- GEN:PROVIDERCOUNT total -->416<!-- /GEN --> built-in entries (<!-- GEN:PROVIDERCOUNT apikey -->323<!-- /GEN --> API category, <!-- GEN:PROVIDERCOUNT oauth -->41<!-- /GEN --> OAuth category, <!-- GEN:PROVIDERCOUNT freeAll -->37<!-- /GEN --> free, <!-- GEN:PROVIDERCOUNT webCookie -->14<!-- /GEN --> web-cookie); auth modes vary by entry.
2. [Free Models](free-models.html): <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> static free models across <!-- GEN:PROVIDERCOUNT freeProviders -->37<!-- /GEN --> providers, including <!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> keyless, and what keyless does and does not mean.
3. [Combos](combos.html): fallback chains and the other routing strategies.
4. [Failover & Rate Limits](failover-rate-limits.html): what happens on a `429`
   or a provider error, and the circuit breaker.
5. [Provider Compliance & Risk](compliance.html): which lanes are official
   APIs, published free tiers or browser sessions.

## Spend fewer tokens

1. [Token Saver](token-saver.html): RTK compression, output styles, and the
   opt-in [tool-loop watch](token-saver.md#tool-loop-watch).
2. [Reversible Compaction](reversible-compaction.html): large outputs parked
   behind a marker the model can expand again.
3. [Usage & Analytics](usage-analytics.html): measure what the savers saved on
   your own traffic.

## Configure and secure it

1. [Dashboard](dashboard.html) and [Settings](settings.html): every option in
   the UI.
2. [Security](security.html): credential vault, key hashing, dashboard-token
   scopes, reversible PII placeholders, guardrails, and audit records with
   their documented limits.
3. [Governance](governance.html): per-key rate limits, budgets, plans,
   allowlists, and a [fair-share scheduling hint](governance.md#fair-share-scheduling),
   which is not a reserved quota.
4. [MCP Server](mcp.html): the built-in MCP endpoint for agents.

## Deploy and operate

1. [Deploy with Docker](deploy-docker.html) or
   [Deploy on a VPS or Render](deploy-render-vps.html).
2. [Operations](operations.html): updates, snapshots, backups and
   troubleshooting.
3. [Database](database.html): SQLite storage and `DATA_DIR` paths.

## Look things up

- [API](api.html): the main endpoint groups.
- [CLI](cli.html): every command and environment variable.
- [Architecture](architecture.html): how a request is routed internally.
- [Parity](parity.html) and [Advanced Features](advanced-features.html): what
  was ported, from where, and in which release.
- [Screenshots](screenshots.html): the dashboard, page by page.

## Compare

- [9RouterX vs LiteLLM](vs-litellm.html), [vs OpenRouter](vs-openrouter.html),
  [vs OmniRoute](vs-omniroute.html) and [vs 9Router](vs-9router.html).
- [Comparison](comparison.html): all of them side by side, with check dates.
- [Gateway benchmark](benchmark.html): the method and the latest measured run.

## What is in the box

| Area | What you get |
|---|---|
| Proxy APIs | OpenAI Chat, Claude Messages, Responses, embeddings, images, video, audio, search, batches |
| Routing | [Combo strategies](combos.html), including `lkgp`, budgets and family warnings; arena uses a limited direct path |
| Token savers | RTK and compression/output styles; opt-in tool-loop watch with protocol-dependent coverage |
| Governance | Per-key rate limits, budgets, plans, allowlists, and a fair-share scheduling hint, not a reserved quota |
| Security | Credential vault, key hashing, dashboard-token scopes, reversible PII placeholders, guardrails, and audit records with documented limits |
| Agents | MCP server endpoint (see the [MCP guide](mcp.html)), A2A endpoints, multi-target webhooks, team cost centers |
| Operations | Docker, tunnels, updates, automatic snapshots, sensitive remote JSON backups, supplied proxy harvest, and local doctor/onboarding status |

## Which version am I on?

```bash
9routerx version
```

Some features arrived in a specific release. Where that matters, the page says
so: [Advanced Features](advanced-features.html) lists which release each port
landed in, and flags the ones that are still on a branch rather than in a
release you can download.

## Search and contributing

The search box at the top of the sidebar searches titles, headings and body
text across every page. The URL carries the query (`?q=...`) and the section
(`#...`), so a result can be shared as a link.

To change the docs or the code, read [Contributing](contributing.html); the
people behind the project are on [Owner & Contributors](team.html).
