---
title: 9RouterX vs LiteLLM
order: 24
section: Under the Hood
---
# 9RouterX (9Router in Go) vs LiteLLM
LiteLLM is a Python SDK plus a proxy server; 9RouterX is a single Go binary
with an embedded dashboard. Both are OpenAI-compatible LLM gateways, so the
choice is mostly about runtime and operations.
**Short answer:** pick 9RouterX for a zero-dependency native binary with a
built-in dashboard; pick LiteLLM if you are already in the Python ecosystem and
want its SDK inside your own Python code.
## What each one is
- **LiteLLM** (`BerriAI/litellm`) is a Python library and proxy: call 100+
  LLMs in OpenAI format. Installed via `pip`/`uv`, Docker, Helm.
- **9RouterX** is a Go gateway: OpenAI/Anthropic-compatible routes, embedded
  Svelte dashboard, single binary.
## Feature comparison
| Aspect | 9RouterX | LiteLLM |
|---|---|---|
| Runtime | Single native Go binary | Python (SDK + proxy server) |
| Install | One binary / npm wrapper / Docker | `pip`/`uv`, Docker, Helm/Terraform |
| Providers | <!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> registry entries | <!-- GEN:COMP:litellm:providers -->100+<!-- /GEN --> (per its README) |
| Embedded dashboard | Yes (Svelte 5, in the binary) | Admin dashboard (separate UI) |
| Per-key budgets | Yes (`internal/budget`, per-key USD ceilings) | Yes (virtual keys, spend tracking) |
| Caching | Semantic + prompt + sticky-TTL | Per-project caching |
| Guardrails | Yes (`internal/guardrails`) | Yes |
| Library use | Gateway/binary only | Also an importable Python SDK |
| License | MIT | Open source + commercial enterprise tier |
→ Sources: LiteLLM README via gh; Last verified: <!-- GEN:COMP:litellm:checked -->2026-12-15<!-- /GEN -->; 9RouterX counts from its
own registry. Latency claims ("8ms P95") are LiteLLM's own and not compared here.
## When NOT to use 9RouterX
- You need an LLM SDK to call from inside Python application code (LiteLLM's
  library mode).
- Your deployment is already standardized on Python packaging and Helm.
- You need LiteLLM's specific enterprise support contract.
## When to use 9RouterX
- You want a single binary with no Python runtime and no virtualenv.
- You want the dashboard embedded, not a separate service.
- You value Go-native performance and a small container footprint.
See [Architecture](architecture.html) for the runtime layout.
