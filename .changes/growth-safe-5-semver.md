## Added
- Release workflow now WARNs when a PATCH tag (x.y.N, N>0) is cut while
  `.changes/` holds `## Added` entries: a new user-facing feature is normally a
  MINOR bump. Advisory only — the owner still decides.
## Notes
- Tagging stays owner-only (agent never creates a tag); this only surfaces the
  mismatch at tag time so it is not a silent semver drift.
## Verification
- Patch-detection logic checked for 1.8.0 (skip), 1.8.1 (check), 2.0.0 (skip),
  1.8.10 (check); `python yaml.safe_load` parses release.yml.
