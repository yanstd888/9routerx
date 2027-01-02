## Fixed
- Release the Google AI plan fold goroutine when the Gemini stream writer stops early: the pipe reader is closed on return so a blocked pipe write fails instead of leaking the fold and its upstream body.

## Verification
- `TestGaipStreamGeminiReleasesFoldOnEarlyReturn` drives the capped stream and asserts the fold goroutine is gone (fails before the fix, passes after).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`.
