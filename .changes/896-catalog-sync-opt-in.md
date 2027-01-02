## Changed

- The background models.dev catalog sync is now opt-in: it only downloads on the 24h timer when `ROUTERX_CATALOG_SYNC=1` is set, instead of phoning a third-party catalog by default. The on-disk catalog still loads at startup and the manual `POST /api/models/catalog-sync` trigger remains an operator action.

## Verification

- `go test -count=1 ./internal/providers/` — `TestCatalogSyncOptInGate` pins default-off (no dial without the opt-in) and the `=1` gate.
