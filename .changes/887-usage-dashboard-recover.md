### Fixed
- The usage dashboard's four concurrent reads now recover goroutine panics
  into that read's error (500 for required reads, optional-card fallback for
  cache-hit) instead of crashing the whole gateway, which the Chi recoverer
  cannot prevent outside the handler goroutine.

### Verification
- `TestRunUsageReadRecoversPanicIntoError`;
  `go test ./internal/handlers/ -run 'UsageDashboard|RunUsageRead'` green.
