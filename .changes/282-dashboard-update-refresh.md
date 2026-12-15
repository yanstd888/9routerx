## Fixed
- Dashboard update banner no longer serves a stale answer for up to 6h after a
  release: `/api/update/check` now uses `updater.RefreshCheck`, which bypasses
  the freshness window (single-flight, enabled setting and failure-fallback to
  the previous cache unchanged). Background ticker keeps cache-first behavior.

## Verification
- `TestRefreshCheck_BypassesFreshnessWindow` (internal/updater): fresh cache is
  a hit for `EnsureFreshCheck`, a forced fetch for `RefreshCheck`, and a
  disabled check never dials the channel.
- `go test ./internal/updater/ ./internal/handlers/dashboard/ -count=1`
