## Fixed
- HuggingChat upstream `status=error` events and top-level `{"error":...}` lines now surface as an upstream failure instead of a successful `finish_reason: "stop"` / `[DONE]` response.

## Verification
- `TestForwardHuggingChatUpstreamError` and `TestHuggingChatConvertUpstreamError` in `internal/proxy/executor/huggingchat_test.go`; `go test ./internal/proxy/executor/ -count=1`.
