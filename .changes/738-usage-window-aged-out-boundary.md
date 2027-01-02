### Fixed
- `internal/handlers/usage_window_cache.go` now subtracts aged-out rows with the
  same half-open boundary the sliding window counts (`[oldCutoff,newCutoff)`),
  via the new `GetUsageHistoryAgedOut` query in `internal/db/usage.go`. Rows
  exactly at the new cutoff stay counted, and rows exactly at the old cutoff
  are removed.

### Verification
- `TestUsageWindowCache_AgedOutBoundaryRows` covers both boundary rows; it
  fails against the old `(oldCutoff,newCutoff]` query with
  `prompt tokens = 100, want 200`.
- `go test ./internal/handlers ./internal/db -count=1` and
  `go vet ./internal/handlers/ ./internal/db/` pass.
