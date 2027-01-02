## Fixed
- Web-cookie tool-call replies with several tool-call blocks now return every call instead of only the first (triage finding 344); overlapping marker/fenced/brace candidates are deduplicated by span.

## Verification
- `TestParseWebCookieToolCallReplyMultipleCalls` (red on `main`, green with the fix).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
