### Fixed
- Provider connection status now treats only a non-null, unexpired
  `modelLock_*` timestamp as a live cooldown. A null lock (written by
  `UnlockConnectionModel`) or a past timestamp no longer keeps a recovered
  connection marked as throttled or unavailable. Triage finding #242.

### Verification
- Regression test `TestHasActiveCooldown` in
  `internal/providers/connection_status_test.go` covers null, expired, empty,
  non-string, malformed timestamp/JSON and mixed locks.
- `gofmt -l internal/providers` clean, `go test ./internal/providers -count=1`,
  `go vet ./internal/providers`, and
  `go test ./internal/db ./internal/handlers/dashboard -count=1` pass.
