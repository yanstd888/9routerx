### Fixed
- Daily-cost admission now reserves the remaining headroom for requests that
  cannot be priced (unpriced model, malformed or oversized body). Previously
  they skipped the in-flight reservation, so a concurrent burst overshot the
  daily cap. At most one such request runs per key at a time.
- Bodyless requests (e.g. `GET /v1/models`, file listings, batch polls) are
  excluded from the reservation: they neither hold nor require headroom while a
  priced request is in flight.
- A rejection caused only by an in-flight reservation while spend is still
  below the limit now returns `Retry-After: 1`, `X-Cost-Limit: reserved` and a
  transient message instead of advertising a wait until UTC midnight.

### Verification
- Added `TestDailyCostLimitReservesZeroEstimate`; against the old code the
  second concurrent request returns 200 instead of 429.
- Added `TestDailyCostLimitBodylessRequestNotBlocked` and
  `TestDailyCostLimitContentionRetryShort`; against the previous commit the
  bodyless GET is refused and the contention 429 carries `Retry-After: 39600`.
- `go test ./internal/middleware -count=1`, `go vet ./internal/middleware/`
  and `golangci-lint run --new-from-rev origin/main ./internal/middleware/...`
  pass.
