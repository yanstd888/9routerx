### Fixed
- `RestartHeadroomProxy` now aborts with `ErrStopFailed` when the managed
  proxy cannot be terminated, instead of starting a second proxy on the same
  port. The pid file is kept for a later retry.

### Verification
- Added `TestRestartHeadroomProxyAbortsWhenTerminateFails`.
- `go test ./internal/headroom -count=1` and
  `go vet ./internal/headroom/` pass.
