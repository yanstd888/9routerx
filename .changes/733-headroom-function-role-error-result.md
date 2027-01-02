### Fixed

- Headroom guard: legacy `role:"function"` error tool results are now treated as tool failures and skip compression, matching `role:"tool"` messages.

### Verification

- `TestUnsafeForCompression_FunctionRoleError` (function-role error result is unsafe under `standard` intensity).
- `go test ./internal/headroom -count=1`
- `go vet ./internal/headroom/`
