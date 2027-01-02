## Fixed
- Proxy-pool auto-scan aborts the cycle instead of marking a pool dead when the probe is cut short by context cancellation.

## Verification
- `TestScanCycleAbortsOnCancel` (cancels ctx during a blocking fake probe; asserts no dead entry and no deletion). `go test ./internal/proxypool_daemon/ -count=1`, `go vet`, `gofmt -l` clean.
