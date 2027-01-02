## Fixed

- A 429 that names its reset now parks the connection for that window in every carrier the routed providers use: GLM's prose reset instant (UTC+8), Google/Antigravity `quotaResetTimeStamp` metadata, OpenAI-compatible `x-ratelimit-reset*` / `ratelimit-reset` / `retry-after-ms` headers, and numeric `retry_after` / `retry_after_ms` / epoch `resets_at` body fields. The cap on a provider-named reset rises from 2h to 7d (weekly windows reset past 2h, so the old cap re-picked the exhausted account every 2h); a reset naming no time keeps the classifier's exponential backoff, and a past or nonsense reset is ignored or capped at 7d.
- A roster/quota-locked combo member is skipped loudly, with the reason and recovery time, instead of silently dropping to the combo tail; Codex exhaustion reports its recovery time the same way.
- A 429 is cooldown, never permanent auto-prune eviction: rate-limited connections are not permanently disabled by the resilience sweep. Stacked on the memberHealth API PR, whose pool aggregation reports the earliest reset this parking produces.

## Verification

- `go test -count=1 ./internal/handlers/chat/ ./internal/resilience/` green (per-format reset parsing, 7d ceiling, locked-skip logging, roster blocked-until); `go vet` clean.
