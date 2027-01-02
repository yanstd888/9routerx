---
title: 9RouterX vs 9Router
order: 23
section: Under the Hood
---
# 9RouterX (9Router in Go) vs 9Router
9RouterX is a Go port and evolution of 9Router. If you are deciding between
them, this page states what each one is, in plain terms, with the reasoning
kept separate from the numbers.
**Short answer:** pick 9RouterX if you want a single native binary with no
Node.js runtime and an embedded dashboard; pick 9Router if you want the
original JavaScript/Next.js implementation and its larger upstream provider
list.
## What each one is
- **9Router** (`decolua/9router`) is the original gateway: JavaScript on
  Node.js with a Next.js web app. It connects coding tools to 40+ providers
  with auto-fallback.
- **9RouterX** is an independent Go + Svelte 5 evolution of it (also building
  on `luqman-v1/9router-go`). Same problem space, native single binary.
## Feature comparison
| Aspect | 9RouterX | 9Router (decolua) |
|---|---|---|
| Runtime | Single native Go binary + embedded Svelte 5 dashboard | JavaScript / Node.js + Next.js |
| Install | One binary (~58 MB linux-amd64, v1.14.0), zero runtime deps | `npm i -g 9router` (needs Node.js) |
| Providers | <!-- GEN:PROVIDERCOUNT total -->417<!-- /GEN --> built-in registry entries (categories, not auth-flow counts) | <!-- GEN:COMP:9router:providers -->40+<!-- /GEN --> (per its README) |
| Free models | <!-- GEN:PROVIDERCOUNT freeModels -->248<!-- /GEN --> across <!-- GEN:PROVIDERCOUNT freeProviders -->37<!-- /GEN --> providers (<!-- GEN:PROVIDERCOUNT keyless -->24<!-- /GEN --> keyless) | <!-- GEN:COMP:9router:models -->100+<!-- /GEN --> (per its README) |
| Dashboard | Svelte 5 + Vite + Tailwind 4, embedded in the binary | Next.js React app |
| Database | Embedded SQLite, drop-in schema-compatible | Same SQLite schema |
| License | MIT | MIT |
| Token saving | Token Saver suite + reversible compaction | RTK token compression (-40% claim) |
| Measured footprint (2026-12-16) | 54 MB on disk, 993 ms startup, 6.6 MB idle RSS | 63 MB, 4675 ms, 6.1 MB |
| Measured throughput (mock, c10 / c100) | 23.4 / 11.3 req/s (193 and 284 of 500 failed at c50 / c100) | 190 / 188.4 req/s (0 failed) |
| Measured p50 latency (c1 / c100) | 81.3 / 4417.4 ms | 12.7 / 510.1 ms |

→ Sources: 9Router README and repo metadata via gh; Last verified: <!-- GEN:COMP:9router:checked -->2026-12-15<!-- /GEN -->; 9RouterX
counts from its own registry (`tools/sitegen/providercount`). Star counts move
constantly and are deliberately omitted here. Performance rows are medians of 3
runs on one Windows host against a mock upstream; method and full table in
[Gateway benchmark](benchmark.html).
## When NOT to use 9RouterX
- You need the exact JavaScript/Next.js stack for an existing deployment that
  already depends on it.
- Your team standardizes on Node.js tooling and a Go binary is a foreign
  artifact to operate.
- You specifically want the original upstream's provider list as-is.
## When to use 9RouterX
- You want one binary, no Node runtime, and a dashboard embedded in it.
- You value per-key budgets, reversible compaction, and a token-saver suite.
- You want the drop-in SQLite compatibility so you can migrate from 9Router
  without a data export.
See the [Migration](migration.html) page for moving a database across.
