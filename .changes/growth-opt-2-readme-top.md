## Changed
- README top now follows the 10-section order: badge bar, language
  switcher (moved from the bottom), What is 9RouterX?, non-affiliation
  disclaimer, Quick Start (3 steps), Secure by Default, problem→solution
  table, What's New, comparison table, Research References.
- Added a "What's New" block (replaced each release, not stacked), a
  3-step Quick Start (npm / go install / Docker + Termux), a "Secure by
  Default" paragraph grounded in code (loopback bind, RequireApiKey,
  ROUTER_MASTER_KEY, per-key budgets), and a 6-row problem→solution table.
- Renamed the verbose second "Quick Start" to "Detailed Installation &
  Setup Guide" to remove the duplicate heading/anchor.
- Added icon mappings in `tools/sitegen/icons.go` for the four new README
  sections (whats-new, secure-by-default, what-problem-does-it-solve,
  detailed-installation--setup-guide) so `TestEveryCurrentReadmeSectionHasAnIcon`
  and `TestInjectIconsCoversEveryMarker` stay green.
## Fixed
- Stale hardcoded "394 providers" alt-text on the Why hero corrected to 395.
## Verification
- `go run ./tools/sitegen -out /tmp/_site_growth` builds green; all new
  sections render in `readme.html` (What's New, Quick Start, Secure by
  Default, problem table, Detailed Installation, language switcher).
- provider counts re-derived from source: `go run ./tools/sitegen/providercount`.
