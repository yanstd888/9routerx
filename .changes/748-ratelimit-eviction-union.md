### Fixed
- Rate-limiter eviction now triggers on the largest per-key map instead of the
  RPM window map alone, and sweeps the union of keys. Concurrency-only and
  TPM-only keys no longer grow `active`/`tokens` without bound.

### Verification
- Added `TestEvictionTriggersWithoutWindows`; against the old code the maps
  keep 101 and 100 entries instead of at most 9.
- `go test ./internal/middleware -count=1` and
  `go vet ./internal/middleware/` pass.
