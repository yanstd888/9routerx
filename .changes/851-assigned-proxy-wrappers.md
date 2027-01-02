### Fixed

- `internal/proxy/proxy_egress.go`: `transportProxyIsAssigned` returned false for every wrapped/custom `RoundTripper` because it only recognised `*http.Transport` and `*FallbackTransport`. A proxy-pool failover transport was therefore treated as ambient egress, and a failed pool request could be replayed over the host's real IP. Wrapper transports can now report assignment through `AssignedProxy() bool`; the existing no-direct-replay marker is also recognised as assigned egress; and `poolFailoverTransport` reports itself as assigned.

### Verification

- `go test ./internal/proxy ./internal/handlers/chat -count=1` -> ok
- `go vet ./internal/proxy ./internal/handlers/chat` -> clean
- Red-before: restoring `internal/proxy/proxy_egress.go` to origin/main fails the new wrapper cases in `TestProxiesViaAssignment` and `TestLaxPoolTrafficNeverReachesTheProviderDirectly` (the provider answered once over the real IP); the fixed file passes.
