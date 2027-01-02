### Fixed
- OAuth refresh waiters no longer park on the dedup flight for the full 60s
  timeout after their request goes away: `DedupRefresh` waits via `DoChan`
  and abandons on context cancel while the leader keeps running detached and
  still caches the rotated token. The Gemini-native handler now threads its
  request context into the refresh instead of `context.Background()`.

### Verification
- `TestDedupRefreshWaiterAbandonsOnContextCancel`;
  `go test ./internal/proxy/oauth/` and chat OAuth/Refresh tests green.
