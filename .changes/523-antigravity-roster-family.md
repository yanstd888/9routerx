## Fixed
- Antigravity discovery rosters now match models by family and expire after 5 minutes, so a family/tier id mismatch or a stale snapshot no longer blocks Helium/Hydrogen lanes until restart (#519).

## Verification
- `HOME=$(mktemp -d) ROUTERX_BLOCK_NET=1 go test -count=1 ./...`
- `HOME=$(mktemp -d) ROUTERX_BLOCK_NET=1 golangci-lint run --new-from-rev=origin/main ./...` — 0 issues
- `TestAntigravityRoster_MatchesTieredFamily`, `TestAntigravityRoster_Expires` — RED on old implementation, GREEN with fix
