### Fixed
- Pattern pricing no longer lets the mini globs shadow full-size models:
  `gpt-4o-*` and `o1-*` now carry full-size rates, while `gpt-4o-mini*` and
  `o1-mini*` are matched first for the mini family.

### Verification
- Added `TestPatternPricingDoesNotShadowFullSizeModels`; before the change it
  reports `gpt-4o-2024-08-06` and `o1-preview` at the mini rates.
- `go test ./internal/pricing -count=1` and `go vet ./internal/pricing/` pass.
