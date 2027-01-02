### Fixed
- `validateContentBlocks` in `internal/headroom/client.go` now rejects a
  non-empty string message replaced by `""`, matching the existing rule for
  text blocks inside array content. Previously compression could silently
  delete string message content.

### Verification
- Added `TestValidateContentBlocksRejectsEmptyStringReplacement`; it fails
  against the old logic with
  `non-empty string content replaced by empty string must be rejected`.
- `go test ./internal/headroom -count=1` and
  `go vet ./internal/headroom/` pass.
