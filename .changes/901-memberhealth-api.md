## Added

- `GET /api/combos` now derives `memberHealth[]` per combo member (status, last error and when, cooldown recovery time) from connection rows, so a dead or cooling-down member is visible before traffic falls through to it. Pool state aggregates order-independently: a member is `ok` while any connection is usable, otherwise `cooldown` until the earliest reset. Nothing is stored server-side.

## Verification

- `go test -count=1 ./internal/handlers/dashboard/ ./internal/models/ ./internal/db/` green (`TestComboMemberHealth`, `TestComboMemberHealthNodePrefixAlias`, `TestComboMemberHealthPoolAggregation`, `TestComboMemberHealthNoAuthAndHistoricalError`); `go vet` clean.
