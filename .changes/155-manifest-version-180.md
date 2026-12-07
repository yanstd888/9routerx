## Fixed
- `version.json` (the stable updater manifest) still advertised `1.7.0`
  after the v1.8.0 bump, so the release gate rejected tag `v1.8.0`. The
  bump in #154 updated `VERSION` and the updater fallback but skipped the
  manifest; `scripts/bump-version.sh 1.8.0` sets all three together.
## Verification
- `grep latestVersion version.json` now reads `1.8.0`.
- release.yml's per-platform downloadUrls/sha256s are rewritten by the
  manifest-publish job after the binaries are built.
