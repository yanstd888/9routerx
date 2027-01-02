## Fixed
- MiniMax Code token refresh: the shared single-flight mint no longer inherits the first caller's cancellation. A caller that goes away returns its own `ctx.Err()` while the flight keeps running (on a detached, timeout-bounded context) for the remaining waiters.

## Verification
- `TestRefreshMiniMaxCode_WaiterSurvivesLeaderCancel` and `TestRefreshMiniMaxCode_CancelledWaiterReturnsOwnCtxErr` (both fail on the pre-fix tree), plus `go test ./internal/proxy/oauth/ -count=1`, `go vet ./internal/proxy/oauth/`.
