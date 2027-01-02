## Fixed
- Web-cookie tool replies no longer drop ordinary fenced JSON examples when a tool call is present; only fences that are tool calls are removed from the content.

## Verification
- `TestParseWebCookieToolCallReplyFencedCleanup` in `internal/proxy/executor/web_cookie_tool_bridge_test.go` (red before the fix, green after).
