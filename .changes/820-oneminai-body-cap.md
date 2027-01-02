## Fixed
- 1min.ai executor now returns an explicit upstream error when a stream or response body exceeds 10MB instead of serving silently truncated output.

## Verification
- `go test ./internal/proxy/executor -count=1` (`TestForwardOneminaiRejectsOversizedBody`, `TestForwardOneminaiMalformedJSON`).
