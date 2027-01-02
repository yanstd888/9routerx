### Fixed

- Cursor agent run frame: `cursorBuildAgentRunFrame` treated the last user message as the final message and truncated history there, so on a tool-continuation turn the assistant tool call and tool result after it never reached the model. Trailing messages are now folded into the current turn text instead of being dropped.

### Verification

- `TestCursorAgentRunFrameKeepsTrailingToolTurn` builds the frame for `[user, assistant(tool_calls), tool]` and asserts the tool call and tool result text are encoded; it fails before the fix and passes after.
- `gofmt -l` clean, `go test ./internal/proxy/executor/ -count=1` ok, `go vet ./internal/proxy/executor/` clean.
