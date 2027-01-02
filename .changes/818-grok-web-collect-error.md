## Fixed
- grok-web collect path now returns a 502 upstream error when the NDJSON stream carries an error chunk instead of serving a 200 completion with a partial answer and `finish_reason: stop`.

## Verification
- `TestGrokCollectToClientUpstreamError` (fails on origin/main with `err = nil`, passes with the fix)
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean
