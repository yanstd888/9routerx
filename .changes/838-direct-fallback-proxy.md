## Fixed
- The proxy fallback's Direct leg no longer inherits `HTTP_PROXY`/`HTTPS_PROXY`: it is built with `NewDirectSafeTransport` (`Proxy` nil) instead of `NewSafeTransport`, so a refused ambient proxy cannot persist through the fallback.

## Verification
- `TestDefaultDirectIgnoresEnvironmentProxy` in `internal/proxy/fallback_transport_test.go` (fails before the fix, passes after).
- `go test ./internal/proxy -count=1`, `go vet ./internal/proxy/`, `gofmt -l` clean.
