### Fixed
- `HeadroomClient.Compress` now runs `unsafeForCompression` before taking the
  Responses-native branch. Native bodies carrying an error tool result or a
  protected/unknown tool no longer reach `/v1/compress`.

### Verification
- Added `TestHeadroomClient_NativeErrorOutputSkipsCompression`; with the guard
  disabled it fails with `compressor called 1 times, want 0`.
- Native compression tests now use the known `bash` tool so they still
  exercise the native path instead of being skipped by the unknown-tool rule.
- `go test ./internal/headroom -count=1` and `go vet ./internal/headroom/` pass.
