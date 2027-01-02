### Fixed
- AutoClaw loopback waiters are bound to the listener generation they joined, so a late callback from a torn-down login can no longer close the listener a newer login installed.

### Verification
- `go test ./internal/handlers/oauth -run TestAutoclawLoopback -count=1`
- `go test ./internal/handlers/oauth -count=1`
- `go vet ./internal/handlers/oauth/`
