### Fixed
- AutoClaw 401 retry no longer replays the pre-rotation refresh token: the forced refresh presents the token returned by the first rotation and persists its own rotated pair for the next turn (triage finding 250).

### Verification
- `go test ./internal/proxy/executor/ -run TestAutoclaw401RetryUsesRotatedRefreshToken -count=1 -v`
- `go test ./internal/proxy/executor/ -count=1`
- `go vet ./internal/proxy/executor/`
- `gofmt -l internal/proxy/executor/` (no output)
- `golangci-lint run --new-from-rev origin/main ./internal/proxy/executor/...` (0 issues)
