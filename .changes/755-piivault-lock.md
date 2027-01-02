### Fixed
- `piivault.NewDetokenizer` now checks and copies the session entry map
  while holding `sessionsMu`, closing a data race with concurrent `Tokenize`
  calls that mutate the same map.

### Verification
- Added `TestNewDetokenizerCopiesUnderLock`; against the old code it fails
  every run with `fatal error: concurrent map iteration and map write`.
- `go test ./internal/piivault -count=1` and
  `go vet ./internal/piivault/` pass.
