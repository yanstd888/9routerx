## Fixed
- GHE Messages aggregation no longer panics when a `message_start` frame omits the `message` payload: the map stays initialized so `message_delta` and the final message construction are safe.

## Verification
- `TestGHEAggregateMessagesMissingStartMessage` (panic before fix, graceful `NoCompletionInStream` error after).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
