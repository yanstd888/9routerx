## Fixed
- Proxy-pool auto-scan no longer marks a pool dead (and deletes it when unbound) when the pool has no usable URL; empty or malformed URL lists are skipped instead. Triage finding 371.

## Verification
- `TestScanCycleNoProbeableURLs` in `internal/proxypool_daemon/scan_test.go` (fails on origin/main, passes with the fix); `go test ./internal/proxypool_daemon/ -count=1`, `go vet ./internal/proxypool_daemon/`, `gofmt -l` clean.
