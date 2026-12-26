## Fixed
- Redacted proxy userinfo from logs and error text in the connections proxy, including authority fragments the inner `net/url` error echoes on its own.
- Sent the Gemini provider probe key in `x-goog-api-key` instead of the URL query, and sanitized probe errors.
- Marked the Kiro auto-import response (refresh token, IDC client secret) `Cache-Control: no-store`.
- Path-escaped device codes and stripped poll URLs (PKCE verifier, nonce, state) from device-flow error messages, including URLs quoted inside the wrapped transport error and relative query strings.
- Preferred the provider-specific `X-Provider-API-Key` over `?apiKey=` on the voices and CLI-tool settings endpoints and marked keyed responses no-store; the query form still works but is logged as deprecated. `X-API-Key` stays the gateway credential and is never forwarded upstream.

## Verification
- `go test ./...`, `go vet ./...`, `golangci-lint --new-from-rev=origin/main` (0 issues), gosec ratchet (652, baseline 652).
- New regression tests: `TestRedactProxyURLError_KeepsReasonDropsUserinfo`, `TestRedactProxyURLError_ScrubsAuthorityFragments`, `TestHandleValidateProvider_GeminiSendsKeyInHeader`, `TestHandleValidateProvider_GeminiProbeErrorDoesNotLeakKey`, `TestHandleKiroAutoImport_NoStore`, `TestDevicePollErrorsRedactURLSecrets`, `TestQoderPollErrorRedactsVerifier`, `TestRequestAPIKeyPrefersProviderHeader`, `TestHandleAudioVoices_NoStoreWhenKeySupplied`, `TestOptionsFromQueryReadsProviderAPIKeyHeader`, `TestRedactURLError_ScrubsWrappedURL`, `TestRedactURLError_ScrubsRelativeQuery`, `TestCLIToolGetNoStoreWhenKeySupplied`.
