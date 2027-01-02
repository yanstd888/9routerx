## Fixed

- FreePI token queue: housekeeping no longer drops a slot with pending waiters, which could orphan a waiter until `waitMax` and return `ErrFreepiQueueTimeout` despite the slot being released.

## Verification

- `TestFreepiTokenQueueSweepKeepsWaiterSlot` (fails on `main`, passes with the fix).
- `gofmt -l`, `go vet ./internal/proxy/executor/`, `go test ./internal/proxy/executor/ -count=1`.
