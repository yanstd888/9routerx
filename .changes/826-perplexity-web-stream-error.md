## Fixed
- perplexity-web streaming: a failed turn now closes the committed SSE response with an in-band error frame and `[DONE]` instead of returning a retryable 502 that the fallback layer could answer with a second payload, and it no longer caches the partial answer in the session ledger.

## Verification
- `TestPerplexityWebStreamFailureEndsInBandWithoutCaching` (upstream error event and an injected failing ResponseWriter).
- `go test ./internal/proxy/executor -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
