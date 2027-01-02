### Added
- Response Watermark settings now expose a configurable list of provider footer texts to strip (one per line, `...` supported as a wildcard). Only listed texts (plus the built-in patterns) are removed, and only from the end of the answer. Configured texts that would match a line of the 9RouterX footer are ignored so the product watermark is never stripped.

### Fixed
- `Apply Proxy` → Round-robin now binds all active proxy pools through an `__all__` sentinel resolved live per request instead of a capped/stale snapshot. Requests rotate across active pools, skip pools whose members recently failed, and fail explicitly instead of silently dialling direct when no pool is usable.

### Verification
- `go test -count=1 ./internal/middleware/ ./internal/handlers/chat/ ./internal/db/ ./internal/handlers/dashboard/`
- `go test -count=1 ./...` (exit 0)
- `cd web && bun test src && bun run ratchet:svelte && bun run build`
