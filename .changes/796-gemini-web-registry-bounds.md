### Fixed
- `geminiWebParseModelRegistry` now reads the tier and capacity flag fields
  through the bounds-checked `geminiWebPayloadAt` helper. The old guard only
  proved the model list at index 15 existed, so a registry payload of 16 or 17
  elements panicked with `index out of range` (triage finding 289).

### Verification
- `TestGeminiWebParseModelRegistryShortPayload` covers 15/16/17/18-element
  payloads carrying a valid model list. On the old code the 16-element case
  panics `index out of range [16] with length 16` at `gemini_web_payload.go:372`;
  it passes with the fix.
- `go test ./internal/proxy/executor/ -count=1` and
  `go vet ./internal/proxy/executor/` pass.
