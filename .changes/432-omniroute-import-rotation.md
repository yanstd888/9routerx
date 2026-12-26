# OmniRoute catalog port, connection import and Antigravity rotation (PR 432)

## Added
- `internal/providers/omniroute_port.go`: the OmniRoute provider catalog ported
  as 145 strictly distinct 9RouterX lanes (AGENTS.md §3) — id, alias, category,
  auth type, service kinds, model catalog and wire contract only, never the
  TypeScript implementation. Covered ids (already published under a historical
  lane) and excluded ids (blocked by a pinned repository contract) are recorded
  with their reason; `tinycms-web` is the one OmniRoute id that was neither
  covered, excluded nor ported and is now ported with its 22-model catalog and
  `tcw` alias. Contract tests pin the counts, both alias tables and the
  no-cross-provider-aliasing rule.
- `internal/importer`: reads an OmniRoute `storage.sqlite` (read-only) and
  imports active provider connections (api-key rows sealed by the vault, oauth
  rows carried as data payload, existing ids skipped, backup taken first,
  confirm flag required) plus `KeepOnlyCombo` to reduce the combo list to one
  named combo, creating it from the intelligence-ranked ladder when missing and
  clearing the strategy-map entries of removed combos.
- `intelligence` combo strategy: re-ranks a combo's members by the model
  intelligence table at request time (unknown models last), and
  `POST /api/combos/auto-intelligence` builds or refreshes one strongest-first
  ladder from the models the gateway can actually reach (`?limit=N`, 1–50).
  Providers overview: live available-models count plus active/total connection
  and auth-type breakdown.
- Hermetic multi-account Antigravity coverage (`ROUTERX_BLOCK_NET=1`): two
  accounts get two distinct ids, every active connection rotates, a 429/quota
  verdict falls through to the next connection and parks only the account that
  failed, and an Antigravity request or failure never touches an `opencode`
  connection (AGENTS.md §3).
- Soft `GOMEMLIMIT` default: host-bounded (80% of RAM, capped at 1800 MiB) when
  `9ROUTERX_GOMEMLIMIT` is not set, so a small gateway box does not grow until
  the OOM killer intervenes.

## Fixed
- Antigravity OAuth sign-in no longer overwrites a `providerConnections` row
  owned by another provider when the predictable `ag-<sha256(email)[:12]>`
  connection id is taken: the exchange reads the owning provider, mints a fresh
  `ag-<random>` id instead of touching the foreign row, and scopes its update to
  `AND provider = 'antigravity'`.
- `GET /api/models/available` gives the dashboard a dashboard-scoped
  available-models count; the overview no longer reads the engine route
  `GET /api/models?connected=1` whose 401 against the SPA session cookie was
  treated as an expired session (opening the overview logged the operator out).
- Stale-tab recovery for lazy view chunks: a chunk left open across a deploy
  rejected and left an endless spinner; `loadView()` reloads the tab once per
  session (`vite:preloadError` included) and `ChunkLoadError` offers a Reload
  button when even the retry fails.
- Combo create/update persist a submitted strategy instead of dropping it;
  SVG-only provider artwork resolves instead of requesting a missing `.png`.
- Windows pid-file identity check normalizes 8.3 short paths and case, so a
  live daemon under a path with a space is no longer reported as "not running".
- Config and clientconfig tests are hermetic: ambient `PORT` no longer leaks
  into `.env` precedence cases and the path test no longer false-positives on
  8.3 short names in the temp directory.
- Provider node prefix seeds moved off `ac`: the port publishes `ac` as the
  `atlascloud` alias, so a node claiming it now answers 409 `PREFIX_CONFLICT`.

## Verification
- `ROUTERX_BLOCK_NET=1 go test ./... -count=1` (exit 0), plus targeted
  `go test ./internal/providers ./internal/handlers/oauth
  ./internal/handlers/chat ./internal/handlers/dashboard
  ./tools/sitegen/providercount` green after the rebase onto `origin/main`.
- `cd web && bun test src scripts` (1027 pass), `bun test e2e/` (88 pass),
  `bun run build` exit 0, `bun run ratchet:svelte` → 0 unresolved identifiers,
  baseline 60; `bunx oxlint --deny-warnings` exit 0.
- `go build ./...` and `go vet` clean; counts regenerated with
  `go run ./tools/sitegen/providercount -write` and pinned by
  `TestDocsCountsMatchSource`.
