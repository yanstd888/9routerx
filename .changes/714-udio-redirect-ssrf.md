### Fixed
- Udio music requests now re-run the SSRF guard on every redirect hop, so a redirect to a private or cloud-metadata address is refused instead of dialed.

### Verification
- `go test ./internal/handlers/media -run TestUdio -count=1` (`TestUdioRedirectStaysGuarded` covers a redirect to `169.254.169.254` and a benign loopback redirect)
- `go test ./internal/handlers/media -count=1`
- `go vet ./internal/handlers/media/`
