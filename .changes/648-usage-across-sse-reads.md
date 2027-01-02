### Fixed

- Token usage, including cached tokens, is now recorded for streamed passthrough responses whose usage event is larger than one read, such as `/v1/responses` turns with a big `response.completed` event. The autoclaw executor is fixed too.

### Verification

- `go test ./internal/proxy/executor -count=1 -run PassthroughUsageAcrossReads`
- `TestStreamResponse_PassthroughUsageAcrossReads`
