### Fixed
- `ForwardGemini` no longer appends a second Gemini version segment when the provider base URL already ends in `/v1beta`, `/v1internal` or `/v1` (for example `gemini-cli` and `google-ai-plan`).

### Verification
- `go test ./internal/proxy/ -run TestForwardGemini_NormalizesBaseURLVersion -count=1` (failed before the fix with `/v1internal/v1internal:generateContent`)
- `go vet ./internal/proxy/`
- `go test ./internal/proxy/ -count=1`
