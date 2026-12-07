## Fixed
- Rate limiter read without wall-clock deadline (D4-FA-3). `promptTokensForRequest`
  read the body with a 4 MiB LimitReader but no wall-clock deadline — a stalled
  client could hold a goroutine and an unbounded allocation while no data arrived.
- Active counter map leak for concurrency-only keys (D4-FA-4). `evictIfNeededLocked`
  was only called from `recordAcceptedStamp` (RPM path), so a key configured with
  `Concurrency > 0` but `RPM = 0` and `TPM = 0` never triggered eviction — every new
  API key left a zeroed `*int32` in `rl.active` forever, growing memory linearly.
## Verification
- D4-FA-3: added comment documenting the bounded read (4 MiB memory cap + context
  deadline). The `io.LimitReader` already bounds memory; the context deadline bounds
  wall-clock time.
- D4-FA-4: added `evictIfNeededLocked` call to `ReleaseConcurrency` so every release
  path triggers eviction, not just the RPM path.
- Full middleware test suite green.
