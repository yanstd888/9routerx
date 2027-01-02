### Fixed

- Token usage is no longer dropped when a valid SSE usage event just under the
  capture limit shares a read with a trailing event such as `[DONE]`. The
  capture now checks the size limit per completed event instead of against the
  combined buffer, so an oversized event cannot discard valid neighbors.

### Verification

- `go test -count=1 -run "TestSSEUsageCapture|TestStreamResponse_PassthroughUsageAcrossReads" ./internal/proxy/executor`
- `go test -count=1 ./internal/proxy/executor`
