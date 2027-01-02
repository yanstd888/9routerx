## Fixed
- Proxy health sweep no longer keeps a stale `health` entry for a harvest-pool URL that was pruned after reaching the failure threshold. The entry is deleted before the URL is dropped, so a rediscovered URL starts clean instead of inheriting old `fails`/`disabled` state.

## Verification
- `TestSweep_PrunedHarvestURLDropsHealthEntry` prunes a failing harvest URL, reinserts it, runs one successful sweep and asserts no inherited fails/disabled state. Fails on `main` (`got map[fails:2 lastFail:...]`), passes with the fix.
- `gofmt -l`, `go test ./internal/proxypool_sweeper/ -count=1`, `go vet ./internal/proxypool_sweeper/` all clean.
