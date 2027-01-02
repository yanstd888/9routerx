## Fixed

- Argon quota tier isolation: an exhausted `gemini-4-argon-high` parks the bare `gemini-4-argon` ID (which may resolve to high) but no longer parks explicit medium/low requests. Family weekly/session buckets still park every Argon tier. Both verdict paths (the boolean gate and the reason/recovery variant selection logs from) agree. Stacked on the 429 reset/roster PR, which introduces the shared check-model expansion this fixes.

## Verification

- `go test -count=1 -run TestAntigravityQuota_ArgonTierIsolation ./internal/handlers/chat/` green; full chat package green.
