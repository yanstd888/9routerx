### Fixed
- The TPM prompt estimate now charges inline media (base64 data URLs, image,
  audio and video blocks, base64 sources and Gemini `inline_data`) a flat
  `mediaBlockTokens` instead of one token per four base64 characters. A few-MB
  attachment no longer reads as roughly a million text tokens.

### Verification
- Added `TestEstimatePromptTokensChargesMediaFlat`; against the old estimator
  both 4 MB cases return `1048592` tokens.
- `go test ./internal/middleware -count=1` and
  `go vet ./internal/middleware/` pass.
