### Fixed
- Codex requests that already carried a client `include` list (e.g. `logprobs`) never received `reasoning.encrypted_content`, losing multi-turn reasoning continuity when reasoning effort was set and `store=false`. The required entry is now merged into the client list instead of the whole list being skipped.

### Verification
- `go test ./internal/proxy/executor/ -count=1`
- `go vet ./internal/proxy/executor/`
- `gofmt -l internal/proxy/executor/` (clean)
- Red-before: `TestInjectCodexReasoningInclude_MergesClientInclude` failed on the origin/main code and passes with the fix.
