## Fixed
- Edge relay functions deployed from the media dashboard now require a per-deployment shared secret on every request and can restrict `x-relay-target` to a configured host allowlist; `Authorization`/`Cookie` never reach a host outside it.
- Media lanes no longer retry a failed proxied request directly when the proxy was assigned, no longer forward every caller header to the provider, and no longer retry after caller cancellation.

## Verification
- `go test -count=1 ./internal/handlers/media/ ./internal/handlers/chat/ ./internal/handlers/dashboard/ ./internal/proxy/ ./internal/db/` plus full `go test ./...`; `go vet ./...`; `golangci-lint run --new-from-rev=origin/main ./...` = 0 issues; gosec ratchet 652/652 (baseline).
- New regression tests: `TestNetlifyRelayRejectsRequestWithoutSecret` (runs the deployed relay source in node: missing/wrong secret = 401, disallowed host = 403, no fetch), `TestDoDirectOrClientRefusesDirectEgressForAssignedProxy`, `TestDirectReplayErrorLogsAndAllowsUnassignedFallback`, `TestForwardableUpstreamHeader`.
