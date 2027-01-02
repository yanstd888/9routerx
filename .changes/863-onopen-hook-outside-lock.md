## Fixed
- Circuit-breaker open notification (`onOpen`) fired while the breaker mutex was held; it now runs after unlocking, so a slow DB/webhook hook no longer blocks breaker operations and a hook that re-enters the breaker no longer deadlocks.

## Verification
- `TestOnOpenHookRunsOutsideLock` and `TestSlowOnOpenHookDoesNotBlockOtherBreakerOps` in `internal/resilience/circuitbreaker_onopen_unlock_test.go` (both fail on main, pass with the fix); `go vet ./internal/resilience/`, `go test ./internal/resilience/ -count=1`.
