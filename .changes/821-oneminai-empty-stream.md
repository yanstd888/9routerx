## Fixed
- 1min.ai streams that carry no content chunk now report an upstream failure (502) instead of a normal-looking zero-content completion.

## Verification
- `TestForwardOneminaiStream` covers a content event (passes through), an empty body and an unparseable content event (both must be a 502 upstream failure with no `[DONE]`); `go test ./internal/proxy/executor/ -count=1`.
