## Fixed
- Zed JSON Lines streams are now framed through a closable reader: `zedJSONLToSSE` returns `io.ReadCloser` and both call sites close it, so the framing goroutine exits instead of blocking in `Write` when the consumer stops reading early.

## Verification
- `TestZedJSONLToSSEReturnsReadCloser` (fails on `origin/main`: `zedJSONLToSSE returns io.Reader, want io.ReadCloser`) and `TestZedJSONLToSSECloseStopsWriter` (writer goroutine exits after `Close`).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
