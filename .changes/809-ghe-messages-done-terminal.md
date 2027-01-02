## Fixed
- GHE Messages streaming now ends the scan on a `[DONE]` terminator as well as `message_stop`, so a stream that ends with `[DONE]` is no longer reported as a 502 truncated stream and its usage is recorded.

## Verification
- `TestGHENativeMessagesStreamTerminates` in `internal/proxy/executor/ghe_copilot_messages_test.go` covers SSE ending in `data: [DONE]` (no `message_stop`) and in `message_stop`; both must return nil and record usage. The `[DONE]` case failed with a 502 before the fix.
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
