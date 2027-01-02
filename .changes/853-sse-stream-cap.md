## Fixed
- The SSE relay reports an upstream stream that runs past `MaxUpstreamBodyBytes` as `ErrUpstreamStreamTooLong` instead of ending it as a clean EOF, so a truncated response is no longer relayed as a finished one.

## Verification
- `TestScanEventsStreamCap` and `TestScanEventsStreamCapKeepsNoFinalEvent` in `internal/proxy/sse_scanner_cap_test.go`.
