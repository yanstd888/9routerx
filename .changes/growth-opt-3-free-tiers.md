## Added
- `docs/reference/FREE_TIERS.md`: per-provider free-tier table with quota,
  reset window, card requirement and a dated source link for every number,
  plus a methodology section. Providers without a published figure are listed
  as **unknown (console-only)** rather than estimated.
- README Free Providers section now links to it.
## Verification
- Every table row is copied from `web/src/lib/freeTierCatalog.ts`
  (the dashboard's own catalog) or `internal/providers/freemodels.go`.
- No numbers without a source link.
