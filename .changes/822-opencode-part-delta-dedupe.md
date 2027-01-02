## Fixed
- OpenCode Server streaming no longer repeats part text when a `message.part.delta` replays content already delivered by a full `message.part.updated` for the same part (triage finding 321).

## Verification
- New `TestOpenCodeServerPartDeltaAfterFullUpdate` in `internal/proxy/executor/opencode_server_event_test.go`: a full part update followed by a delta for the same part emits the content once. Fails on the previous code, passes with the fix.
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
