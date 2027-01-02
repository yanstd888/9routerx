### Fixed

- Antigravity search token refresh now runs under `handlerutil.RecoverWorker` with a deferred channel reply, so a panic in the refresh goroutine no longer crashes the gateway or leaves the handler blocked; the search falls back to the original token.

### Verification

- New test `TestHandleSearch_AntigravityRefreshPanicFallsBackToOriginalToken` covers a panicking refresher: the handler answers 200 and the upstream receives the original token.
