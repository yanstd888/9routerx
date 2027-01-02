### Fixed
- grok-web NDJSON scanning no longer drops error-only lines: an upstream `{"error":{...}}` line without `result.response` now ends the stream with an error chunk instead of leaving an empty answer (triage finding 310).

### Verification
- `go test ./internal/proxy/executor/ -run TestGrokScanNDJSONErrorOnlyLine -count=1` (red before the fix: `chunks = [{err: delta:after ...}]`; green after)
- `go test ./internal/proxy/executor/ -count=1`
- `go vet ./internal/proxy/executor/`
- `gofmt -l internal/proxy/executor/grok_web.go internal/proxy/executor/grok_web_test.go` (no output)
