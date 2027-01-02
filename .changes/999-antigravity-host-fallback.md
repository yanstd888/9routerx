## Fixed

- Antigravity/gemini-cli chat keeps the daily Cloud Code host first (as merged in #882) and falls back to the current host only when the daily host itself appears gone: transport failure, 404/410, or gateway 5xx. Quota/auth/client verdicts (429/401/403/400), context cancellation, and deterministic translation/construction errors never fall back. A fallback-host 429/401/403 is discarded in favour of the original daily error, so it cannot forge a quota verdict against an entitled account.
- The gemini-cli provider BaseURL no longer carries the `/v1internal` suffix request construction appends itself, which doubled the URL.
- Antigravity media lanes (image/search/STT) strip the legacy `v1internal` suffix from the host the same way, instead of building a doubled path.

## Verification

- `go test -count=1 ./internal/proxy/ ./internal/providers/` green; Antigravity media tests green (`TestForwardGeminiHostFallback`, `TestForwardGeminiFallback429DoesNotForgeQuota`, `TestForwardGeminiTranslateErrorDoesNotRetry`, `TestGeminiCLIRequestURLNotDoubled`, `TestAntigravityGenerateContentURLNotDoubled`); `go vet` clean. Full `internal/handlers/media` has one pre-existing failure on main in the build sandbox (`TestTargetPrivate_RespectsAllowPrivateNetworking/blocked:_public_name`, DNS-dependent), unrelated to this change.
