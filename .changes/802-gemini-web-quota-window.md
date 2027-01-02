### Fixed
- Gemini Web quota now classifies the 5-hour and weekly windows by the RPC row's `unit` id instead of guessing from the credit magnitude, and merges per-model rows deterministically so the last bucket in slice order can no longer decide the 5-hour numbers (triage finding 291).

### Verification
- `go test ./internal/proxy/executor/ -run TestGeminiWebQuotaWindowTotals -count=1 -v`
- `go test ./internal/proxy/executor/ -count=1`
- `go vet ./internal/proxy/executor/`
- `gofmt -l internal/proxy/executor/` (no output)
