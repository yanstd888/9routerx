## Fixed
- A malformed assigned proxy pool URL is now rejected by the transport instead of silently falling back to the ambient proxy or a direct dial.

## Verification
- `TestMalformedProxyURLIsRejected` fails against the old fallback and passes with the fix; `go test ./internal/proxy/... -count=1`; `go vet ./internal/proxy/...`.
