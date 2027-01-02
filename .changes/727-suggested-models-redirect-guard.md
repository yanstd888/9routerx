### Fixed
- `internal/handlers/suggestedmodels.go`: the caller-controlled feed URL is now re-guarded on every redirect hop. `CheckRedirect` re-runs `proxy.AssertDispatchURLAllowed` and `handlerutil.AssertPublicURL` with the same `allowLocal` decision as the initial URL, so a `302` pointing at an internal target is refused even behind an egress proxy, where the dialer only sees the proxy address.

### Verification
- `TestSuggestedModelsRedirectIsGuarded` (302 to `169.254.169.254` and to a credentialed loopback URL): the redirect target is never fetched; it was fetched once before the fix.
- `go test ./internal/handlers/ -count=1` and `go vet ./internal/handlers/` pass.
