### Fixed
- Cheaper Inference inference dispatch no longer rides the generic transient retry ladder: a 502/503/504 used to be re-sent up to three times, which could run a hidden second generation behind the client's back. The dispatch context now carries `proxy.WithoutTransientRetry`, honored by `retryTransientUpstream` (finding 266).

### Verification
- `TestForwardCheaperInferenceDispatchNeverRetries`: upstream answers 503, asserts exactly one request reaches the server for both chat and responses surfaces. Red before the fix: `inference dispatch reached upstream 4 times, want exactly 1`.
- `gofmt -l` clean; `go vet ./internal/proxy/ ./internal/proxy/executor/`; `go test ./internal/proxy/ ./internal/proxy/executor/ -count=1` pass.
