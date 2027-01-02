### Fixed
- `hasUnsafeToolResult` now checks legacy `role: "function"` messages against
  the protected/unknown tool rules, as it already did for `role: "tool"`.
  Function-role output from a protected or unknown tool is no longer sent to
  the compressor.

### Verification
- Added `TestHasUnsafeToolResult_FunctionRole`; the protected and unknown
  cases fail against the old role check.
- `go test ./internal/headroom -count=1` and
  `go vet ./internal/headroom/` pass.
