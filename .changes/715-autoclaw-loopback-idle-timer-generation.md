### Fixed

- AutoClaw loopback idle timers are tagged with a generation, so a stale timer callback can no longer stop the listener a newer login installed.

### Verification

- `go test -count=1 -run TestAutoclawLoopback ./internal/handlers/oauth/` (includes the new `TestAutoclawLoopbackStaleIdleTimerSparesNewLogin`)
- `go test -count=1 ./internal/handlers/oauth`
- `go vet ./internal/handlers/oauth/`
- `golangci-lint run --new-from-rev origin/main ./internal/handlers/oauth/...`
