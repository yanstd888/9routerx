### Fixed
- Gemini Web rotation no longer skips a full interval after a failed renewal: the next due time is recorded only once the renewed credential is stored, so a failed rotation or a failed write is retried on the next tick (triage 294).

### Verification
- `go test ./internal/proxy/executor -run TestGeminiWebRotateConnection -count=1 -v`
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
