### Fix: GAIP fold-release test expects the body-cap error

- What changed: `TestGaipStreamGeminiReleasesFoldOnEarlyReturn` now accepts `proxy.ErrUpstreamStreamTooLong` as the expected end of its endless upstream, and still asserts that the fold goroutine is released.
- Why: the SSE scanner reports a stream that runs past `MaxUpstreamBodyBytes` as a truncation error, not a clean EOF, so the old assertion failed on `main`.
- Verification: `go test ./internal/proxy/executor -run TestGaipStreamGeminiReleasesFoldOnEarlyReturn -count=1` and `go test ./internal/proxy/executor -count=1` pass locally.
