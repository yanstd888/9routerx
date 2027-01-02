## Fixed
- Command Code Goat chat sanitizer no longer drops `tool_result` content that is not a plain string: block-array and object payloads are JSON-marshaled into the text part instead of becoming empty.

## Verification
- Regression test `TestSanitizeCommandcodeGoatChatBody_ToolResultBlockArrayContent` (fails before the fix, passes after).
- `gofmt -l` clean, `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`.
