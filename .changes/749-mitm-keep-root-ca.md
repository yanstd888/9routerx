### Fixed
- `EnsureRootCA` no longer regenerates the root CA when the existing one cannot
  be loaded. Only a missing file mints a new CA; a corrupt PEM, permission
  error or transient read failure is returned, so a trusted CA is not
  overwritten and cached leaves stay valid.

### Verification
- Added `TestEnsureRootCAKeepsUnreadableCA`; against the old code the call
  succeeds and rewrites both files.
- `go test ./internal/mitm -count=1` and `go vet ./internal/mitm/` pass.
