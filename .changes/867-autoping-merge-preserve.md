## Fixed
- Auto-ping settings merges no longer delete stored connection or schedule entries that could not be parsed, such as a hand-edited schedule missing `enabled`.

## Verification
- `TestMergeConfigPreservesUnparsedStoredEntries` in `internal/schedule/autopingconfig_roundtrip_test.go`; `go test ./internal/schedule -count=1`; `go vet ./internal/schedule/`.
