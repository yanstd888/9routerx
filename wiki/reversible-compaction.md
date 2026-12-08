---
title: Reversible Compaction
order: 28
section: Under the Hood
---
# Reversible Compaction
Reversible compaction is how 9RouterX shrinks a long conversation without
permanently throwing context away. When a tool output or file is too large to
keep inline, it is parked in a recall store and replaced in the prompt by a
small marker the model can read back from.
**Short answer:** a big payload is stored under an id like `[9rx-ref:abc123]`
and a compact marker replaces it in the prompt. The model can pull the original
bytes back with a `get_original_context(id)` tool call. Nothing is silently
lost.
## How it works
1. The gateway sees a payload that would blow the context window.
2. It parks the payload in a recall store (`internal/reversiblerecall`) under a
   stable id derived from its content.
3. It swaps the payload for a short marker (`[9rx-ref:<id>]`) in the prompt.
4. If the model needs the original, it calls `get_original_context(id)` and the
   gateway returns the bytes verbatim.
## Recall window
A parked payload stays recallable for a bounded time. The default TTL is
**6 hours** (`DefaultTTL` in `internal/reversiblerecall/store.go`); after it
lapses the payload is gone and the marker can no longer be recalled. The bound
keeps memory from growing without limit.
## Why this matters
Non-reversible compaction drops data. A model that read half a build log and
then needs the failing line has no way back. With reversible compaction the
information is still there — it just is not occupying every request.
## Related
- [Token Saver](token-saver.html) — the compression suite this pairs with.
- [Failover & Rate Limits](failover-rate-limits.html) — what happens when a
  provider rate-limits you.
## Limits
- A recalled payload is only available while its TTL is unexpired.
- The recall store is per-gateway-process; restarting the gateway clears
  parked payloads.
