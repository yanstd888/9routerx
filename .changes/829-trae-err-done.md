## Fixed
- Trae streaming responses now close with a finish chunk and `data: [DONE]` after an upstream `error` event instead of ending the SSE stream mid-flight and leaving clients waiting.

## Verification
- `TestForwardTrae_StreamErrorEventTerminates` in `internal/proxy/executor/trae_test.go`.
