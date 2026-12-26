## Fixed

- `internal/handlers/dashboard/settings.go`: `verifyDashboardPassword` now logs and rejects (returns false) when `GetSettingsRaw` fails instead of falling back to the bootstrap/initial password; `changeDashboardPassword` propagates the settings read error. Numeric settings reject NaN, Infinity, negative and fractional values. `boolToInt` only treats `true`/`1` as enabled and logs/defaults every other shape to disabled.
- `internal/handlers/dashboard/auth.go`: login reads settings with `settingsOrFail`; a storage error returns 503 `"settings unavailable, try again"` instead of evaluating SSO-only or the password path from an empty map.
- `internal/handlers/dashboard/totp.go`: `readTOTPConfig` returns an error for storage, type and decode failures instead of reporting "2FA disabled"; TOTP status, enrollment and login return 503 with the operator message `"two-factor configuration unreadable; fix the stored TOTP settings"`. `totpLoginGate` re-reads the config under the TOTP/backup-code locks and records the consumed step.
- `internal/guardrails/engine.go` + `internal/handlers/chat/guardrail_cache.go`: added `FailClosedEngine`; a policy resolve error blocks the request (`reason: "guardrail policy unavailable"`, detector `"policy_unavailable"`) and is not cached, so the next request retries.
- `internal/budget/budget.go` + `internal/handlers/chat/combo_budget.go`: added `budget.CheckErr`; combo budget lookup and spend-read failures return 503 `"combo budget unavailable, try again"` instead of allowing a $0.00 budget.
- `internal/handlers/chat/hidden_models.go`: per-key and global read errors are logged individually; a partial/failed read is never cached (`loadHiddenModels` returns `ok=false`), while the current request keeps the documented fail-open visibility behavior because hidden models do not grant access.
- `internal/auth/session.go` + `internal/handlers/oauth/redirect.go` + `internal/handlers/sso/sso.go`: added `auth.ForwardedHeader`, which only trusts `X-Forwarded-Host`/`X-Forwarded-Proto` from a trusted proxy and uses the last hop; direct clients spoofing those headers fall back to `r.Host`/the request scheme.
- `internal/handlers/media/embeddings_test.go`: added the real `guardrail_policies` and `guardrail_logs` tables to the minimal media test schema so the new fail-closed guardrail path is exercised instead of seeing a missing table.

## Review follow-up

- `internal/auth/session.go`: `ForwardedHeader` now walks every header field, not only the first, and still takes the last non-empty hop; `ReserveLoginAttemptCancelable` releases a reservation (including a lock installed by that same attempt) when the caller hits an infrastructure error.
- `internal/handlers/dashboard/auth.go` + `settings.go`: login and step-up use the error-aware password check and release the reservation on a settings failure, so a 503 no longer consumes an attempt.
- `internal/handlers/dashboard/totp.go`: storage is read before the live copy, so a malformed stored TOTP value is an error even while the live copy is enabled.
- `internal/handlers/dashboard/settings.go`: import validates `apiKeys.hardCutoff` as a boolean (bool or 0/1) instead of letting `boolToInt` turn `"true"` or `2` into a disabled cutoff.
- `internal/guardrails/outbound.go` + `types.go`: an unavailable policy now answers 451 before the status line and closes a committed stream with an explicit error event (OpenAI error + `[DONE]`, Anthropic `event: error`, Responses `response.failed`) instead of a normal stop.
- `internal/handlers/chat/fallback.go`: the guardrail verdict is re-read after every retry path, so a retry that is cut is not accounted as a served turn.
- `cmd/9routerx/reset2fa_cmd.go`: recovery clears any non-cleared stored shape (including a non-object value), verifies the stored value is gone, and only then reports success.
- Tests: forwarded-host tests isolate `TRUSTED_PROXIES`/`TRUST_PROXY` and cover multiple header fields; hidden-model caching goes through `effectiveHiddenModels`; new cases cover reservation cancel, malformed TOTP with a live copy, malformed `hardCutoff`, 451/explicit stream frames, and the reset-2FA shape predicate.
- Follow-up review: `Decision.PolicyUnavailable` reads an explicit field instead of the `policy_unavailable` detector name, so a custom rule with that name is not reported as an infrastructure failure; cancelling a login reservation releases it even after a later request updated the bucket; `totpEnrollmentCleared` treats present-but-mistyped TOTP fields as malformed (repair) instead of cleared.

## Verification

- Before-fix red tests (`before-red-tests.txt`) passed on `origin/main` while demonstrating the bugs: failed settings read accepted the initial password, `boolToInt("true") == 1`, `requestHost` trusted a spoofed `X-Forwarded-Host`, malformed TOTP had no error signal, negative numeric setting was accepted, and a failed hidden-models read was cached.
- After-fix focused tests: `HOME=/tmp/9rx-testhome ROUTERX_BLOCK_NET=1 go test -count=1 ./internal/budget ./internal/guardrails ./internal/handlers/oauth ./internal/handlers/dashboard ./internal/handlers/chat -run 'Phase3' -v` → PASS, exit 0.
- `go vet ./...` → EXIT:0 (before and after).
- `go test -count=1 ./...` with `HOME=/tmp/9rx-testhome ROUTERX_BLOCK_NET=1` → EXIT:0 (before and after).
- `govulncheck ./...` → No vulnerabilities found, EXIT:0 (before and after).
- `GOOS=linux gosec -fmt json -out ... ./...` + `GOSEC_REPORT=... bash scripts/gosec-ratchet.sh` → `gosec issues: 652 (baseline 652)`, EXIT:0 (before and after).
- `bun test src scripts --dots` → 1034 tests across 115 files, 0 fail, EXIT:0 (before and after).
- `bun run ratchet:svelte` → 0 unresolved identifiers, 0 errors, 39 warnings, EXIT:0 (before and after).
