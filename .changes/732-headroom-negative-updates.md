### Fixed

- Headroom native tool-output compression now rejects a negative update count (`updates <= 0`) from `applyToolOutputText`, so a mismatched compressor response is never reported as compression even when a whitespace-heavy request re-serializes smaller with no valid write-back (triage finding 212).

### Verification

- `TestApplyNativeToolOutputs_RejectsNegativeUpdates` (mismatched `tool_call_id` + whitespace-heavy original) fails on the old `updates == 0` guard and passes with `updates <= 0`.
- `TestHeadroomClient_NativeToolOutputCompression/mismatchedResponseWithWhitespaceHeavyBodyIsNotCompressed`
- `go test ./internal/headroom -count=1`
- `go vet ./internal/headroom/`
- `gofmt -l internal/headroom/client.go internal/headroom/client_native_test.go` (clean)
