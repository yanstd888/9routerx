### Fixed

- gemini-web: a streamed turn that already sent HTTP 200 now reports a stream
  that ended without an answer, and a post-stream identity refusal, as an
  in-band SSE error frame followed by the terminator instead of an out-of-band
  `UpstreamError` the client never sees.

### Verification

- `go test ./internal/proxy/executor/ -count=1`
- `go vet ./internal/proxy/executor/`
- `gofmt -l internal/proxy/executor/gemini_web.go internal/proxy/executor/gemini_web_test.go`
- Red before the fix: with `gemini_web.go` restored to `origin/main`,
  `TestGeminiWebAbortsAStreamThatOpenedWithoutAnAnswer` fails on the missing
  error frame and the missing terminator.
