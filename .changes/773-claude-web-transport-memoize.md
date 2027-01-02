### Fixed
- The claude-web lane now reuses one browser-fingerprint TLS client (and its
  connection pool and cookies) instead of building a new one on every
  request.

### Verification
- Added `TestClaudeTransportIsMemoized` (counts factory invocations across two
  `claudeWebDo` calls and asserts the same doer handles both).
- `go test ./internal/proxy/executor/ -count=1`, `go vet
  ./internal/proxy/executor/` and `gofmt -l internal/proxy/executor/` pass.
