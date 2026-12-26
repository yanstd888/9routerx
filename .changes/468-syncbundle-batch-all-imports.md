# perf(syncbundle): batch-load teams, api keys, connections, webhooks

Eliminates O(N) per-item SELECT queries across the syncbundle import and
export paths. Each loop that previously hit the DB once per row now batch-
loads everything in a single `WHERE id IN (...)` query and does O(1)
in-memory lookups.

- `importTeams`: `repo.GetTeamsByIDs()` — one query for all teams
- `importAPIKeys`: `repo.APIKeyIDsExist()` — one query for all key existence
- `importConnections`: `repo.GetProviderConnectionsByIDs()` — one query
- `importWebhooks`: `repo.GetWebhookTargetsByIDs()` — one query
- `exportConnections`: `repo.GetProviderConnectionsByIDs()` — one query
- `exportAPIKeys`: `repo.BillingTeamIDsForKeys()` — one query for team attribution

All batch methods handle sealed (vault) columns identically to the existing
single-ID getters, so credential decryption is unchanged.

Default behaviour is unchanged — only the import/export path gets faster.

## Verification
- `go build ./internal/... ./cmd/...`
- `go test ./internal/db/ ./internal/syncbundle/` — all pass
