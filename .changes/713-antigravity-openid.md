### Fixed

- Antigravity OAuth sign-in now requests `openid` and `email`, and when a token
  response carries no `id_token` it resolves the account email from the Google
  userinfo endpoint instead of keying the connection on the refresh token.
  Refresh tokens rotate on every consent, so the old fallback created duplicate
  connections for the same account. The exchange now fails instead of minting
  an unstable id when the account cannot be identified.

### Verification

- `go test ./internal/handlers/oauth -count=1`
- `go vet ./internal/handlers/oauth/`
