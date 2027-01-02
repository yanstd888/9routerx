## Fixed
- `RunRefreshDeferred` no longer returns `slot.Token` when no refresh is needed. The deferred path now mirrors `RunRefresh` and returns an empty token, so a caller keeps its own credential (iFlow/Kiro apiKey-style secrets are never replaced by the stored access token) and adoption goes through the caller's DB-based path.

## Verification
- `TestRunRefreshDeferredNoRefreshKeepsCallerCredential` (table test: token left by an earlier flight, token left by a failed flight) fails on the old code with `Token = "earlier-flight-token"` / `Token = "rotated-but-unpersisted"` and passes after the fix.
- `go test ./internal/proxy/oauth/ -count=1`, `gofmt -l`, `go vet ./internal/proxy/oauth/ ./internal/handlers/chat/` all clean.
