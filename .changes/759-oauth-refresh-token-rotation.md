### Fixed
- The standard OAuth refresh path (`internal/providers/oauth.go`) no longer
  drops a rotated refresh token. `OAuthTokenResponse` now parses
  `refresh_token`, and `BuildConnectionUpdate` persists it when non-empty, so
  an endpoint that rotates (Google, GitHub, OpenAI) does not leave the spent
  token in the connection row for the next refresh to fail on (triage finding
  243).

### Verification
- `TestRefreshTokenKeepsRotatedRefreshToken` fails on the old code
  (`persisted refreshToken = <nil>, want "rotated"`) and passes with the fix;
  a response without `refresh_token` keeps the stored token.
- `go test ./internal/providers/ -count=1`, `go vet ./internal/providers/` and
  `go build ./...` pass.
