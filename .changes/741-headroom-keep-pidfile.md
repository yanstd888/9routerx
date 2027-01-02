### Fixed
- `StopHeadroomProxy` no longer deletes the pid file when termination fails;
  a later stop can retry instead of orphaning a live proxy.

### Verification
- Added `TestStopHeadroomProxyKeepsPidFileWhenTerminateFails`. It fails
  against the old code with `pid file = 0, want <pid> kept for a later retry`.
- `go test ./internal/headroom -count=1` and
  `go vet ./internal/headroom/` pass.
