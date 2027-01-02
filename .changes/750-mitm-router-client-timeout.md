### Fixed
- The MITM router client no longer carries a 60s `http.Client.Timeout`, which
  covered the whole body read and aborted long SSE responses. The request
  context bounds the call; the cloned default transport keeps
  `ResponseHeaderTimeout` (60s) and `IdleConnTimeout` (90s).

### Verification
- Added `TestRouterClientHasNoWholeBodyTimeout`; against the old client it
  reports `Timeout = 1m0s` and a nil transport.
- `go test ./internal/mitm/handlers -count=1` and
  `go vet ./internal/mitm/handlers/` pass.
