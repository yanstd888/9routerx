### Fixed
- The usage window cache now folds history by row-id change token instead of
  relying only on `MAX(timestamp)`. A row written in the same second as the
  watermark is counted exactly once, and aged-out subtraction skips rows it
  never folded and clamps buckets at zero so they cannot go negative (triage
  finding 208).

### Verification
- `TestUsageWindowCache_SameSecondRowsCountedOnce` fails on the old fold
  (`requests = 1, want 2`) and passes with the id bound, then stays at 2 on a
  third poll (no double count).
- `go test ./internal/handlers ./internal/db -count=1` and
  `go vet ./internal/handlers/ ./internal/db/` pass.
