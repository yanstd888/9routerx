### Fixed
- `BedrockModelFamily` now matches the vendor prefix against both the whole
  model id and the region-stripped family. Bare Bedrock ids such as
  `anthropic.claude-3-5-sonnet-20240620-v1:0` and `xai.grok-4` are no longer
  rejected as the wrong family with `invalid_model`.

### Verification
- Added `TestBedrockModelFamily`; before the fix the bare anthropic and bare
  xAI cases fail with `ok = false, want true`.
- `gofmt -l` clean, `go test ./internal/providers/ -count=1` and
  `go vet ./internal/providers/` pass.
