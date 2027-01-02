### Fixed
- Cursor AgentService streaming tool-call deltas now increment their `index`
  per tool call instead of hardcoding `0`, so multiple tool calls in one turn
  are emitted as distinct entries (`0`, `1`, ...) rather than overwriting the
  same slot (triage finding 276).

### Verification
- `TestCursorStreamState_ToolCallIndices` feeds two `ToolCall` events into
  `cursorStreamState.onEvent` and asserts the emitted delta indices are
  `[0 1]`; it fails on the previous code with
  `tool call indices = [0 0], want [0 1]`.
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`
  and `gofmt -l` pass.
