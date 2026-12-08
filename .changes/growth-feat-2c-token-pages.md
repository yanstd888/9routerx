## Added
- Wiki pages `wiki/reversible-compaction.md` and
  `wiki/failover-rate-limits.md` (section `Under the Hood`).
- reversible-compaction: the `[9rx-ref:<id>]` marker, `get_original_context(id)`
  recall, and the 6-hour default TTL (from `DefaultTTL` in
  `internal/reversiblerecall/store.go`).
- failover-rate-limits: combo strategies, the four circuit-breaker states
  (CLOSED/DEGRADED/OPEN/HALF_OPEN), backoff escalation, rate-limit handling and
  dead-credential pruning (from `internal/resilience`).
- No token-saving percentage claimed here; both pages point to the repo's
  `benchmark/` directory for method.
## Fixed
- failover-rate-limits links FREE_TIERS.md via its GitHub blob URL (it is a repo
  file, not a rendered site page, so the site URL would 404).
## Verification
- `go run ./tools/sitegen -out /tmp/_site_gf2c2` exit 0; sidebar stays at four
  section groups (Pages workflow asserts 4).
- Facts from `internal/reversiblerecall/store.go`, `internal/resilience/`
  circuitbreaker.go and controller.go.
