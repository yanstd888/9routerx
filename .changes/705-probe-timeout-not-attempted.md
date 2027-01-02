### Fixed
- A model probe that reached a provider connection and then hit the context deadline is no longer relabeled "not tested": the not-attempted reason is only recorded when the resolver never chose a connection, so the dashboard reports the provider's real failure instead of a skip.

### Verification
- `go test ./internal/handlers/media -run TestProbeDeadlineAfterDispatchIsNotNotAttempted -count=1` (red before the fix, green after)
- `go test ./internal/handlers/media -count=1`
- `go vet ./internal/handlers/media/`
- `golangci-lint run --new-from-rev origin/main ./internal/handlers/media/...`
