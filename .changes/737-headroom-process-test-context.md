### Fixed
- `internal/headroom/process_test.go` now passes `context.Background()` to
  `FindPython310` and `FindHeadroomBinary`, matching the context-aware
  signatures introduced by #731 and fixing the test build broken by merging
  #731 with #734.

### Verification
- `go test ./internal/headroom -count=1` and `go vet ./internal/headroom/`
  pass.
