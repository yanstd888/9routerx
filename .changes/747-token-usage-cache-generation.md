### Fixed
- The token-spend cache now keeps a generation counter. A read that started
  before an invalidation (a usage insert, a budget reset) no longer stores its
  stale total afterwards and serves it for the whole TTL.

### Verification
- Added `TestTokenUsageCache_InflightReadDoesNotResurrect`; against the old
  code the next lookup returns the cached stale 10 and the reader is called
  once instead of twice.
- `go test ./internal/middleware -count=1` and
  `go vet ./internal/middleware/` pass.
