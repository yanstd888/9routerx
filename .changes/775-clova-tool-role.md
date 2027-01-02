## Fixed
- CLOVA Studio requests in tools mode now forward tool-result messages with `role: "tool"` and their `toolCallId`; role normalization previously rewrote `"tool"` to `"user"`, making the tool-result branch unreachable.

## Verification
- `TestClovaPayloadToolResult` in `internal/proxy/executor/clova_studio_test.go` (red before the fix, green after).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
