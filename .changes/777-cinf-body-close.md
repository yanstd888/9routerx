### Fixed
- Cheaper Inference Responses dispatch now closes the upstream response body on success, covering both stream and non-stream returns (triage finding 265).

### Verification
- `TestCinfForwardResponsesClosesUpstreamBody` (httptest upstream + tracking ReadCloser, stream and non-stream): red before the fix, green after.
- `gofmt -l` clean, `go vet ./internal/proxy/executor/`, `go test ./internal/proxy/executor/ -count=1`, `golangci-lint run --new-from-rev origin/main` -> 0 issues.
