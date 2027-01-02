### Fixed

- Antigravity OAuth token exchange no longer reads the upstream token response body without a size bound. The body is capped at 1MB (`antigravityTokenBodyLimit`, the same `1<<20` LimitReader pattern used across `internal/handlers/oauth/`); an oversized body is rejected with 502 instead of being loaded into memory, while a body exactly at the cap is still accepted.

### Verification

- New `TestHandleAntigravityExchange_RejectsOversizedTokenBody` fails on the pre-fix code (oversized body accepted with 200) and passes after the fix; `TestHandleAntigravityExchange_TokenBodyAtLimitPasses` pins the at-cap boundary.
- `go vet ./internal/handlers/oauth/` clean and `go test ./internal/handlers/oauth/ -count=1` passes.
