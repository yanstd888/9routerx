### Fixed
- The Trae authorization URL is now built from the validated login origin instead of the raw upstream `loginHost`, closing the userinfo/path/backslash allowlist bypass (triage finding 204).

### Verification
- `go test ./internal/handlers/oauth -run 'TestTraeAllowedLoginOrigin|TestHandleTraeAuthorize' -count=1`
- `go test ./internal/handlers/oauth -count=1`
- `go vet ./internal/handlers/oauth/`
- `golangci-lint run --new-from-rev origin/main ./internal/handlers/oauth/...`
