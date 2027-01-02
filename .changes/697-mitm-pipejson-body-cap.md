### Fixed
- MITM `PipeJSON` no longer reads upstream JSON bodies unbounded: a runaway upstream could flood handler memory with an arbitrarily large non-streaming response. Reads are now capped at `constants.MaxUpstreamBodyBytes` (10MB, the existing cap for upstream response reads) via `io.LimitReader(cap+1)`; oversized bodies are rejected before any header is written and the five MITM handlers (copilot, kiro, codex, cursor, antigravity) surface the failure as 502 instead of silently dropping it.

### Verification
- `go test ./internal/mitm/handlers/ -run TestPipeJSON -count=1` (new `TestPipeJSON_BodyOverCapRejected` failed before the fix: oversized body passed through with 200; normal and exact-cap bodies still pass)
- `go test ./internal/mitm/handlers/ -count=1`
- `go vet ./internal/mitm/handlers/`
