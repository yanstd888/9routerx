## Fixed

- Bedrock streaming responses no longer fail with `context canceled`: `ForwardBedrock`
  stopped cancelling a request-scoped timeout when it returned, before the caller read
  `resp.Body`. It now passes the caller's context through, leaving connect bounds to the
  transport dialer.

## Verification

- `TestBedrockStreamBodyReadableAfterForwardBedrockReturns` in `internal/proxy` streams two
  chunks with a delay and reads both after the helper returns; it fails on the old code with
  `context canceled` and passes with the fix.
- `go vet ./internal/proxy/` and `go test ./internal/proxy -count=1` pass.
