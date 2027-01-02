## Fixed
- Cheaper Inference media detection walks `messages`, `input` and `contents` generically (triage finding 257): a single content object, an inline Responses `input[]` item and Gemini `contents[].parts[]` now count as media carriers, matching the pin's `detectMediaParts` call. Mixed media is normalized instead of failing open, and the audio/video transport guard no longer misses those shapes.

## Verification
- `TestCinfNormalizeMixedMediaNonArrayCarriers` (red on `main`, green with the fix).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
