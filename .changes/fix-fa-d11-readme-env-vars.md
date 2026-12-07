## Fixed
- 5 wrong env var names in README.md (D11-FA-1..5). The bare spellings
  (`SEMANTIC_CACHE_MAX_BYTES`, `SEMANTIC_CACHE_MAX_ENTRY_BYTES`, `ROUTE_HEADERS`,
  `URL`, `SERVICE_BACKEND`) are never consulted by the code — operators following
  the README would set env vars that silently do nothing.
## Verification
- All 5 names corrected to the `9ROUTERX_`-prefixed spellings the code actually reads.
- D11-FA-3 also corrects the description: `ROUTE_HEADERS` is a bool toggle for
  response headers, not a JSON object of request headers.
