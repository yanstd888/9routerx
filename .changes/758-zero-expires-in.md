### Fixed

- OAuth token refresh no longer treats a missing `expires_in` as an already-expired token. `OAuthTokenResponse.BuildConnectionUpdate` used the zero value as a literal lifetime and stamped `expiresAt` to now, so `IsExpired` was immediately true and every request refreshed again. `ExpiresIn <= 0` now falls back to a bounded one-hour lifetime (triage finding 244).

### Verification

- `TestBuildConnectionUpdateZeroExpiresInIsNotExpired` fails on the old code (`expiresAt ... is in the past`) and passes with the fallback.
- `go test ./internal/providers -count=1`
- `go vet ./internal/providers/`
- `gofmt -l internal/providers/oauth.go internal/providers/oauth_test.go` (clean)
