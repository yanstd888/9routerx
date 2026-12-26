## Fixed

- `internal/handlers/dashboard/arena.go`, `proxypools.go`, `proxypools_harvest.go`: the job channels are buffered to the batch size, so a producer cannot block forever when every worker exits after `RecoverWorker` swallows a panic.
- `internal/handlers/dashboard/usage_providers.go`: the four usage-fetch goroutines now go through `runUsageFetch`, which always sends a result on the buffered channel in a defer. A panic can no longer leave the receiver blocked on `<-creditsCh`, `<-subsCh`, `<-billingCh`, or `<-userCh`.
- `internal/handlers/chat/usage.go`: the per-key cost/request accounting closure now guards `repo == nil`, matching the ledger closure above it instead of panicking inside the worker.

## Verified already safe (no change)

- `internal/handlers/chat/combo_fusion.go`: the worker send and the collector receive already select on `ctx.Done()`.
- `internal/handlers/dashboard/jailbreak_import.go`: the semaphore release and `wg.Done()` are deferred, so a recovered panic cannot strand `wg.Wait()`.
- `internal/handlers/chat/usage_writer.go`: left untouched as specified; its inline `defer RecoverWorker` pattern cannot hang another goroutine.

## Verification

- New test `TestRunUsageFetchSendsZeroValueOnPanic` forces a panic inside the fetch function and asserts the result channel still receives.
- `HOME=/tmp/9rx-testhome ROUTERX_BLOCK_NET=1 go test -count=1 ./internal/handlers/dashboard -run TestRunUsageFetchSendsZeroValueOnPanic` passes.
- `go vet ./...` exits 0.
- `ROUTERX_BLOCK_NET=1 go test ./... -count=1` exits 0.
- `govulncheck ./...` reports no vulnerabilities.
- `GOOS=linux gosec -fmt json ./...` plus `scripts/gosec-ratchet.sh`: `gosec issues: 652 (baseline 652)`.
- `bun test src scripts --dots` exits 0.
- `bun run ratchet:svelte` exits 0: 0 unresolved identifiers, 0 errors (baseline 0), 39 warnings (baseline 39).
