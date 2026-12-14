### Fixed
- Repeated checks reach the selected provider even when identical requests have used the normal retry budget. Checks respect model assignments during cooldown and preserve provider errors when a spare account is busy or unusable.
- Providers, media and combos show skipped checks separately when accounts are busy, credentials are missing or the result is inconclusive. Skipped rows stay out of **Disable dead models**.

### Verification
- Local upstream tests covered repeated checks, a busy account with a spare, media probes, genuine provider errors, and 1,000 distinct account and model pairs across 50 connections and 20 models. Dashboard tests cover per-row results and retries.
