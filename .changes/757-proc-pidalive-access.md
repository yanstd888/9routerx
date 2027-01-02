### Fixed
- `proc.pidAlive` on Windows no longer reports a live process as dead when
  `OpenProcess` fails with `ERROR_ACCESS_DENIED` (another user or elevated
  process). It now matches the Unix `EPERM` handling.

### Verification
- Added `TestPidAliveAccessDeniedIsAlive`: PID 4 must be alive, an exited
  helper process must not be. The PID 4 assertion fails before the change.
- `go test ./internal/proc -count=1` and `go vet ./internal/proc/` pass.
