### Fixed
- The proxy harvester now creates its "Harvested Proxies" pool under the fixed `harvested` id and appends new proxies to that row, instead of missing the lookup and never updating the pool.

### Verification
- `go test ./internal/proxypool_daemon/ ./internal/db/ -count=1` (new `TestRepoPoolSinkAddKeepsOneHarvestPool`)
- `go vet ./internal/proxypool_daemon/ ./internal/db/`
