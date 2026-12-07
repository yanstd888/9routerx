## Fixed
- No job in any workflow had a `timeout-minutes` setting (D9-FA-11). A hung
  runner burns the 6h GitHub default per job.
## Verification
- Added sensible timeouts: Lint 10m, Changeset 5m, Test 20m, Race 25m,
  Integration 15m, Docker 15m, Cross-compile 15m, Windows 15m, Release
  binaries 30m, Docker push 20m, Pages build/deploy 10m, npm platforms 15m.
- Minimal diff: 17 lines added across 5 workflow files, EOL preserved.
