### Fixed

- `internal/proxy/executor/claude_decloak.go`: the synthetic `text_delta` emitted when a decoy `tool_use` start is converted to text re-asserted `event["index"].(float64)`, panicking (`interface conversion: interface {} is nil, not float64`) when the upstream frame has no numeric `index`. The start handler already parses the index safely, so the parsed value (`syntheticIdx`, default 0) is now carried to the emitter instead of re-asserting.
- Regression test `TestClaudeStreamDecloaker_DecoyStartWithoutIndex`: feeds a decoy `content_block_start` frame without `index`, asserts no panic and synthetic delta `"index":0`.

### Verification

- Red-before on origin/main code: `panic: interface conversion: interface {} is nil, not float64` at `claude_decloak.go:302`.
- `gofmt -l` clean, `go test ./internal/proxy/executor/ -count=1` ok, `go vet ./internal/proxy/executor/` clean.
