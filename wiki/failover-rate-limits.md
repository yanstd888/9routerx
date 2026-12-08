---
title: Failover & Rate Limits
order: 29
section: Under the Hood
---
# Failover & Rate Limits
What 9RouterX does when a provider returns an error or a `429 Too Many
Requests`. The goal is that a long agent run does not stop because one upstream
had a bad moment.
**Short answer:** requests move to the next candidate in the combo strategy,
and a provider that is repeatedly failing is short-circuited by a circuit
breaker so requests stop piling onto it until it recovers.
## Combo strategies
A combo is an ordered list of candidates with a strategy that picks who serves
each request. Strategies include round-robin, complexity routing, cache-aligned
ordering and TTL-pinned sticky routing — each is documented in
[Combos](combos.html).
## Circuit breaker
Each upstream is guarded by a circuit breaker (`internal/resilience`) with four
states:
| State | Meaning |
|---|---|
| `CLOSED` | Normal — requests pass. |
| `DEGRADED` | Failures elevated; passes but logs a warning. |
| `OPEN` | Short-circuits requests until the reset timeout elapses. |
| `HALF_OPEN` | Admits a limited number of probe requests to test recovery. |
Every failed `OPEN → HALF_OPEN → OPEN` probe cycle doubles the backoff, and a
guard prevents the breaker stalling in `HALF_OPEN` when an upstream never
reports back. A status that is not a provider-level failure (for example a
client `400`) does not trip the breaker — it was not the upstream's fault.
## Rate limits
When an upstream answers `429`, the gateway marks that connection unavailable
for its rate-limit window so queued and future requests wait for reset instead
of re-hitting it. Combined with the breaker, this is what stops one account from
accumulating failures until it earns a longer lockout.
## Dead-credential handling
Connections that fail repeatedly and permanently are handled by the resilience
controller: they are auto-pruned (removed from rotation) and can be walked
through a bounded recovery cycle instead of staying in the live pool.
## Related
- [Combos](combos.html) — strategy and budget boundaries.
- [Reversible Compaction](reversible-compaction.html) — context handling
  across a long run.
- [Free Tiers](https://github.com/yanstd888/9routerx/blob/main/docs/reference/FREE_TIERS.md) — reset windows per provider.
## Limits
- Failover cannot invent capacity: if every candidate in a combo is
  rate-limited, the request fails or waits for the earliest reset.
- Reset windows are the provider's, not ours — see the free-tier reference for
  published windows.
