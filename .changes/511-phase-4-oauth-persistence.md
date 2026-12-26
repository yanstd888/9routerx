## Fixed

- `internal/db/dashboard.go`: added `MutateKV(scope, key, mutate)`, a transactional read-modify-write for one KV row with SQLite-busy retry; `ErrNoChange` skips the write, and the callback may re-run, so it must be idempotent.
- `internal/handlers/dashboard/models_auto_disable.go`: the `disabledModels` merge now runs through `MutateKV` inside one transaction instead of read-then-`SetKV`. The callback re-parses the stored list, merges the wanted model ids, and returns `db.ErrNoChange` when nothing is new; `Disabled`/`AlreadyDisabled` are rebuilt from each attempt so a retried callback still answers with the right counts. The dry-run path still reads without writing.
- `internal/db/provider_limits.go`: added `MutateProviderLimits(ctx, nodeID, mutate)` (transaction + SQLite-busy retry, `ErrNoSuchProviderNode` for a missing row) and shared `normalizeProviderLimits`; negative counts and non-RFC3339 contract expiry are still rejected.
- `internal/handlers/dashboard/provider_node_limits.go`: `PUT /api/provider-nodes/{id}/limits` now merges through `MutateProviderLimits` instead of `GetProviderLimits` then `SetProviderLimits`. `mergeLimit` tri-state semantics, contract expiry validation, 400 for an invalid patch and 404 for a missing node are preserved.
- `internal/db/settings_writes.go`: added `MutateSettingsRaw(merge)`, which runs the merge through the existing `updateSettings` settings write lock.
- `internal/handlers/dashboard/currency.go`: the currency rate refresh now merges the fetched rates into the stored settings row inside `MutateSettingsRaw`, so a concurrent settings save cannot drop the merged manual rates.
- `internal/handlers/dashboard/connections.go`: creating a connection that already exists merges the proxy pool inside `MutateConnectionData` (`mergeConnectionPayload`) instead of a snapshot read plus `ReplaceProviderConnectionPayload`.
- `internal/handlers/dashboard/provider_nodes.go`: `syncNodeConnections` edits each connection through `MutateConnectionData` instead of read-then-`UpdateConnectionData`.
- `internal/db/connections.go`: the shared retry bound is now `mutateAttempts` (used by the connection, KV and provider-limit mutations).
- `internal/db/mutate_test.go`: regression tests for concurrent `MutateKV` writers keeping every entry, `ErrNoChange` leaving the row untouched, concurrent `MutateProviderLimits` edits keeping both fields, missing-node `ErrNoSuchProviderNode`, and concurrent `MutateSettingsRaw` writers keeping every key.

- `internal/db/connections.go`: the upsert seals the payload as stored (read back inside the transaction) instead of sealing the incoming payload, so a stored refresh token preserved by the `ON CONFLICT` merge is not redacted away; regression test with an attached vault in `connections_upsert_test.go`.
- `internal/db/vault.go`: nested secret sealing in `SetConnectionData` writes through the transaction (`setConnectionSealed`) rather than a separate repo connection.
- `internal/handlers/dashboard/connections.go`: an explicit `proxyPoolId` inside the `data` object is no longer overwritten by the stored binding, and an opaque (non-object) replacement payload takes the direct replacement path instead of failing JSON merge with a 500.
- `internal/handlers/dashboard/usage_credentials.go`: when persisting rotated tokens fails, the in-memory snapshot still receives the new token values, because the exchange already spent the old refresh token.
- `internal/handlers/oauth/{devin_desktop,google_ai_plan}.go`: reauth without an explicit name keeps the existing custom connection name instead of resetting it to the provider default/email.
- `internal/db/repos_test.go`: test database lives under `t.TempDir()` so its WAL/shm and migration files are removed with the test directory.

## Verification

- `gofmt -l` on all touched Go files → empty.
- `HOME=$(mktemp -d) ROUTERX_BLOCK_NET=1 go test -count=1 ./internal/handlers/dashboard ./internal/db ./internal/handlers/oauth ./internal/app` → all ok (dashboard 37.794s, db 13.002s, oauth 19.157s, app 11.193s), EXIT:0.
- `HOME=$(mktemp -d) ROUTERX_BLOCK_NET=1 go test -count=1 ./...` → EXIT:0.
- `go vet ./...` → EXIT:0.
- `golangci-lint run --timeout 10m --new-from-rev=origin/main ./...` → `0 issues.`, EXIT:0.
- `GOOS=linux gosec -fmt json -out ... ./...` + `GOSEC_REPORT=... bash scripts/gosec-ratchet.sh` → `gosec issues: 652 (baseline 652)`, EXIT:0.
