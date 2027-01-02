## Fixed
- Meta AI cookie refresh failures are no longer cached for the full 10-minute TTL; a transient GraphQL error no longer pins the stale cookie and suppresses retries.

## Verification
- `TestFetchMetaAiFreshCookie_RetriesAfterFailedRefresh` (fails on origin/main, passes with the fix), `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`.
