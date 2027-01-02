## Fixed
- A 429 block no longer resets an operator-configured per-account concurrency cap to the default, so the post-block drain cannot admit more requests than the account may serve.

## Verification
- `TestBlockDoesNotRaiseConcurrencyCap` in `internal/resilience/semaphore_test.go` (fails on `origin/main` with peak in-flight 8 against a cap of 4, passes with the fix).
- `go test ./internal/resilience/ -count=1`, `gofmt -l`, `go vet ./internal/resilience/`.
