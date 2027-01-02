### Fixed
- Background OAuth token refresh no longer rewrites a connection whose stored data is malformed (triage finding 358): the payload is decoded before the single-use refresh token is exchanged, so a partial parse can no longer drop unrelated fields, and the row is left intact.

### Verification
- `TestBackgroundRefreshSkipsMalformedData` (red on `main`: `background refresh exchanged a token it could not persist` and `stored data was rewritten`; green with the fix).
- `go test ./internal/proxy/oauth/ -count=1`, `go vet ./internal/proxy/oauth/`, `gofmt -l internal/proxy/oauth/` clean.
