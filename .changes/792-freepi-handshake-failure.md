### Fixed
- Do not cache a failed FreePI launch handshake as warm: a failed banner-ad fetch no longer suppresses retries for the whole 55-minute TTL.

### Verification
- `go test ./internal/proxy/executor/ -count=1` (new `TestFreepiHandshakeFailureIsNotCached`; red-before captured against `origin/main`)
- `go vet ./internal/proxy/executor/`
- `gofmt -l internal/proxy/executor/` clean
