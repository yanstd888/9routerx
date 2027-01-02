## Fixed
- Bound the Autoclaw refresh error body with `truncateBody`, so an upstream error response cannot leak echoed credentials or a large body into logs and error strings.

## Verification
- `TestRefreshAutoclawRefreshErrorBodyTruncated` asserts the error is bounded and omits a secret placed past the truncation limit; it fails on origin/main and passes with the fix. `go test ./internal/proxy/oauth/ -count=1`, `go vet`, `gofmt -l` clean.
