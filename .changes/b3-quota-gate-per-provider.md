---
bump: patch
---
perf(dashboard): pace live quota reads per provider, not process-wide

The 250ms anti-fleet floor exists so one upstream does not see a burst from
many accounts behind one IP. A single global gate also serialized reads to
unrelated providers: with hundreds of connections one quota-tracker refresh
queued for minutes. Each provider now has its own gate (same floor and
jitter), so a provider's accounts stay paced together while different
upstreams proceed in parallel. Codex reset-credit reads share the codex gate.
