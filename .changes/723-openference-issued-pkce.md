### Fixed
- Openference loopback starts now require a `state`/`code_verifier` pair minted by `HandlePKCEAuthorize` and claim it once, so a caller-supplied pair can no longer plant or replay a login.

### Verification
- `go test ./internal/handlers/oauth -run Openference -count=1`
- `go vet ./internal/handlers/oauth/`
