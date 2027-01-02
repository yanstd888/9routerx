### Fixed
- CommandCode `tool-call` stream deltas now carry the tool call `index`, matching the incremental `tool-input-start`/`tool-input-delta` paths so parallel calls no longer merge into one.

### Verification
- `go test ./internal/proxy/executor/ -count=1`
- `go vet ./internal/proxy/executor/`
- Regression test `TestProcessCommandcodeEvent_ToolCallCarriesIndex` (red before the fix: `idx=0, want 1`).
