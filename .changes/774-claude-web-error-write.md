### Fixed
- `ForwardClaudeWeb` no longer writes a JSON error body before returning the
  error. The fallback ladder retries on the same `ResponseWriter`, so a retry
  could append a second body (or a success stream after a 401). The policy
  gate, missing-cookie, marshal, transport and non-200 branches now return an
  `UpstreamError` (or nil) without writing.

### Verification
- Added `TestForwardClaudeWebErrorLeavesOneJSONBody`; against the old code it
  fails with `attempt 0: executor wrote ... the caller owns the response`.
- `go test ./internal/proxy/executor/ -count=1` and
  `go vet ./internal/proxy/executor/` pass; `gofmt -l` is clean.
