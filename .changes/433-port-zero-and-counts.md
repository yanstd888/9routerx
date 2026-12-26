### Fixed

- `config.Validate` now treats `PORT <= 0` as unset (falls back to default 20128), so the gateway starts even when the environment carries `PORT=0` (common in container images). Previously it rejected the value and the background daemon failed to boot.
- Regenerated `tools/sitegen/counts.json` and documentation count markers to match the current provider counts.
- Fixed `TestAutoIntelligenceComboBuildsStrongestFirst` to include `cc/claude-haiku-4-5-20251001`, which is ranked in the intelligence table.