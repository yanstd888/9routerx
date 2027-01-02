### Fixed

- The read-only directory test for `writeHermesConfig` now skips when directory permissions are not enforced (for example Linux run as root), instead of only skipping on Windows. It probes for a writable temp file after `chmod 0500` and skips if creation still succeeds.

### Verification

- `go test ./internal/handlers/media -run TestWriteHermesConfig_ReadOnlyDirKeepsOldConfig -count=1 -v` passes (skips on Windows), and `go vet ./internal/handlers/media/` is clean.
