## Fixed
- Classify the zcode empty success envelope (`{"code":0,"msg":"","logid":…}` with no completion body, JSON and stream lanes alike) as a retryable 502 with a message naming the condition, instead of surfacing it as a generic "first choice carries no content" model fault. Envelopes that also carry `messages` or `content`, and bodies without a `code` member, pass through untouched.

## Verification
- `TestZcodeEnvelopeError_emptySuccessEnvelopeIsARetryableFault` — two empty-envelope shapes report 502 with the named message.
- `TestZcodeEnvelopeError_envelopeWithCompletionPassesThrough` and `TestZcodeEnvelopeError_codelessBodyIsNotAnEnvelope` — pass-through preserved.
- `go test ./internal/proxy/...` and `go build ./...` clean.
