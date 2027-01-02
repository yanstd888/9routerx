## Fixed
- Emit the prose that precedes a partially received DSML tag instead of counting it as consumed and dropping it from the streamed answer.

## Verification
- `TestDeepSeekScrubberEmitsProseBeforeHeldTag` in `internal/proxy/executor/deepseek_web_dsml_test.go` (fails before the fix, passes after).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
