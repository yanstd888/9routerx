### Fixed
- OAuth authorize callbacks are no longer derived from an untrusted `Host` header (or spoofed `X-Forwarded-Host`): the request host is kept only when it is loopback, an IP literal, the configured listen host, or a known tunnel host, otherwise the fixed loopback callback is used. This closes a poisoned-Host / DNS-rebinding path that could deliver the authorization code to another origin.

### Verification
- `go test ./internal/handlers/oauth -count=1` (two pre-existing Autoclaw tests cannot bind `127.0.0.1:18432` on the dev Windows host; they fail identically on unmodified `main`. With them skipped: `ok`.)
- `go vet ./internal/handlers/oauth/`
- New `redirect_test.go` covers poisoned `Host`, poisoned forwarded host, loopback hosts with port, configured host, and an allowlisted explicit `redirect_uri`.
