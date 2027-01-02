## Fixed
- OpenCode CLI Server catalog lookups no longer hold the catalog mutex during the upstream HTTP fetch, so cached reads and session operations are not blocked by a slow catalog request.

## Verification
- `TestOpenCodeServerCatalogLockDoesNotBlockCachedReads` fails on origin/main and passes with the fix; `go test ./internal/proxy/executor/ -count=1`; `go vet ./internal/proxy/executor/`.
