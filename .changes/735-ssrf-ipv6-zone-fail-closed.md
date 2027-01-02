### Fixed
- SSRF guard: strip IPv6 zone ids before literal parsing, so `[::1%25lo]` and `fe80::1%eth0` are blocked, and fail closed when an address-shaped host cannot be resolved instead of letting it through.

### Verification
- `go test ./internal/handlerutil -count=1`
- `go vet ./internal/handlerutil/`
