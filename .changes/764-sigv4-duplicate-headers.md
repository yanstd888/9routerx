## Fixed
- AWS SigV4 signing no longer emits duplicate SignedHeaders entries when a header map holds the same name in different cases (e.g. `Host` and `host`). The canonical lowercase spelling wins, so the signer's own `host` / `x-amz-*` values cannot be overridden by a caller's duplicate, and the canonical request is deterministic instead of depending on map iteration order.

## Verification
- `TestCanonicalHeadersDeduplicatesCaseVariants` in `internal/proxy/aws/sigv4_test.go`; fails on the previous code with `SignedHeaders = "host;host"`, passes now.
- `go test ./internal/proxy/aws/ -count=1`, `go vet ./internal/proxy/aws/`, `gofmt -l` clean.
