## Fixed
- OpenCode CLI Server streams now assign each tool call in a turn its own
  `tool_calls` delta index instead of restarting at `0`, so multiple tool calls
  are no longer merged into one corrupted entry by OpenAI clients (triage
  finding 322).

## Verification
- `TestOpenCodeServerToolCallIndices` emits two tool-call parts and asserts the
  SSE indices are `[0 1]`; it fails on the previous code with
  `tool call indices = [0 0], want [0 1]`.
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`
  and `gofmt -l` pass.
