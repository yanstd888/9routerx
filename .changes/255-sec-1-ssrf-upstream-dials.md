### Fixed
- SSRF and unguarded upstream dials (security audit, section 1, 33 findings). Server-named and upstream-named URLs were fetched with the gateway's or a provider session's credentials attached and no address guard (gemini-web upload URL, grok Imagine assets, UC web results, kiro catalog region, GHE Copilot with an egress proxy, veo-free artifact). Probe, arena, webhook, OIDC, updater, harvester, tunnel-health and replicate/codex-quota clients followed redirects past their one-time URL check, and several fell back to `http.DefaultClient`. Windsurf and Trae now clamp upstream-named origins to the origins the OAuth client is registered against; the codex proxy validates `app_port` before putting it in a Location header; the jailbreak importer uses the canonical address predicate (it had called `0.0.0.0/8`, NAT64 and 6to4 targets public).
- Every fix reuses the existing guard (`proxy.NewSafeTransport` / `NewDirectSafeTransport` / `NewSafeDialerForProxy`, `AssertDispatchURLAllowed`, `handlerutil.AssertPublicURL`): metadata endpoints are refused unconditionally, private and loopback targets only under the operator's existing opt-ins.

### Verification
- Red-first test for each finding: the test failed on the pre-fix behaviour (the internal target was dialed or the guard was skipped) and passes after the fix.
- `go build ./...`; package test suites of every touched package green; full `go test ./...` run on the branch.
- No new dependencies.
