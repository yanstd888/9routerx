### Fixed
- Quota reservation and accounting (security audit, section 6, 10 findings). The token-quota reservation now holds the request's prompt estimate instead of a constant one token, and is refused when it cannot fit; the hold is released when a later gate refuses the request or when a route records no usage, so a key's quota no longer shrinks on refused calls until an operator resets it. Enforcement counters (cost, requests) are written through a never-dropped path, so a full analytics queue cannot silently discard them, and upstream token counters are clamped at the single ledger choke point before cost is computed. The dashboard password step-up, the MCP server and the A2A bearer check now share the per-IP login lockout instead of allowing unlimited guesses. The notrack lane no longer reports a fabricated prompt-token count derived from the chatcmpl id (the caller's prompt is counted by the existing fallback). A connection stays parked until the later of its rate-limit and OAuth park deadlines.

### Verification
- Red-first deterministic test per finding; every touched package suite green; `go build ./...` clean.
- No new dependencies.
