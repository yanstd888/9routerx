### Fixed

- `internal/handlers/oauth/oauth.go`: `randomString` no longer falls back to `math/rand` seeded with the clock when `crypto/rand` fails; it returns the error, and characters are drawn with rejection sampling so the modulo bias is gone. `pkceVerifier` and `randomUUID` lose their weaker fallbacks too, and every caller now answers 500 or returns an error instead of continuing with a predictable OAuth state, nonce, PKCE verifier or connection id.

### Verification

- `TestRandomStringFailsClosed` and `TestRandomStringRejectsBiasedBytes` in `internal/handlers/oauth/oauth_random_test.go`.
- `gofmt -l internal/handlers/oauth/`, `go vet ./internal/handlers/oauth/`, `go test -count=1 ./internal/handlers/oauth` (the two Autoclaw loopback tests need port 18432 and fail on main too while another process holds it).
