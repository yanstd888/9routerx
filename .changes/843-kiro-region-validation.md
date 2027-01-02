## Fixed
- Reject a non-AWS Kiro `region` from provider-specific data before it is interpolated into the Amazon endpoint hosts, so it can no longer rewrite the request authority.

## Verification
- `TestForwardKiroRejectsInjectedRegion` asserts injected regions send no request; `go test ./internal/proxy -count=1` and `go vet ./internal/proxy/` pass.
