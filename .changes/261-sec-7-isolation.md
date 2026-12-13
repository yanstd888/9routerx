### Fixed
- Data isolation and cache keys (security audit, section 7, 5 findings). The deepseek-web anonymous session key and the meta-web continuation key now include the dispatching API key (meta also the history prefix), so two clients on one connection no longer share a pinned upstream session or a continuation. Semantic-cache entries are scoped to the API key, and the cache key frames each message field and covers every request-shaping field (tool calls, tool-call id, reasoning content, top_p, stop ...) instead of colliding on distinct requests. The prompt cache hashes every shaping field rather than a six-field allowlist.

### Verification
- Red-first test per finding, each reproduced by temporarily removing the fix; executor, semanticcache, promptcache and handlers/chat suites green.
- No new dependencies. Cache key formats changed: the first run after deploy has a cold cache, which is the safe direction (old keys could keep cross-tenant entries reachable).
