### Fixed
- Cursor chat lane re-emitted the whole visible composer text on every thinking frame; it now tracks the emitted length and sends only the newly revealed suffix (triage 272).

### Verification
- `TestForwardCursor_ChatLaneComposerVisibleDelta`: thinking frames `a`, `b`, `c` after the closing tag concatenate to `abc`.
- Red before the fix: `visible content = "aababc", want "abc"`.
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/` and `gofmt -l` all clean.
