### Fixed
- Usage chart no longer caches an entry with nil histogram slices after a history scan error, which panicked on the next delta fold (finding 206).

### Verification
- `go test ./internal/handlers -run TestUsageChartErrorScanThenDeltaNoPanic -count=1` fails with a nil-slice panic before the fix and passes after it.
- `go test ./internal/handlers -count=1` and `go vet ./internal/handlers/` pass.
