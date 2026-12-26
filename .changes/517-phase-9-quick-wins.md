## Fixed
- Nil `%w` wrapping in OAuth and media error paths no longer leaks `%!w(<nil>)` to clients.
- Malformed JSON bodies now report a parse error instead of a misleading "missing field" in media and OAuth handlers.
- `Cache-Control: no-store` on Kiro credential imports and dashboard token list/mint/revoke responses.

## Changed
- OAuth HTTP handlers use `r.Context()` instead of `context.Background()` for request-scoped DB calls.
- `SetupServerRouter` uses one control-plane `ChatHandler` for version, update and catalog-sync routes.

## Removed
- Verified-dead `prompt_miss_singleflight` helper, `RecordBodyAttemptsForTest`, `injectProviderThinking` wrapper, `shared.StatusWriter`, an unreachable Cline block in dashboard connections, and a no-op weekly-cache delete.

## Verification
- `go build ./...`, `go vet ./...`, full `go test ./...`, `golangci-lint --new-from-rev=origin/main` (0 issues), gosec ratchet (652/652).
