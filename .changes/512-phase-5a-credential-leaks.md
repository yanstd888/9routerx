## Fixed
- Redacted proxy userinfo from logs and error text in the connections proxy.
- Sent the Gemini provider probe key in `x-goog-api-key` instead of the URL query, and sanitized probe errors.
- Marked the Kiro auto-import response (refresh token, IDC client secret) `Cache-Control: no-store`.
- Path-escaped device codes and stripped poll URLs (PKCE verifier, nonce, state) from device-flow error messages.
- Preferred `X-API-Key` over `?apiKey=` on the voices and CLI-tool settings endpoints and marked keyed responses no-store; the query form still works but is logged as deprecated.

## Verification
- `go test ./...`, `go vet ./...`, `golangci-lint --new-from-rev=origin/main` (0 issues), gosec ratchet (652, baseline 652).
- New regression tests: `TestRedactProxyURLError_KeepsReasonDropsUserinfo`, `TestHandleValidateProvider_GeminiSendsKeyInHeader`, `TestHandleValidateProvider_GeminiProbeErrorDoesNotLeakKey`, `TestHandleKiroAutoImport_NoStore`, `TestDevicePollErrorsRedactURLSecrets`, `TestQoderPollErrorRedactsVerifier`, `TestRequestAPIKeyPrefersHeader`, `TestHandleAudioVoices_NoStoreWhenKeySupplied`, `TestOptionsFromQueryReadsAPIKeyHeader`, `TestCLIToolGetNoStoreWhenKeySupplied`.
