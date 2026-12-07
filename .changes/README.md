# `.changes/` — Changelog Fragments

Each PR that changes shipped behaviour adds one fragment file here, named
`<pr-number>-<slug>.md` (e.g. `142-fix-oauth-token-vault.md`). The release
script merges all fragments into `CHANGELOG.md` under `## [Unreleased]` and
deletes them after the tag is cut.

## Format

```markdown
## Fixed
- One-line summary of the fix. Reference the issue number if applicable.

## Verification
- How the fix was verified (test name, manual step, CI gate).
```

Use `## Added` for new features, `## Changed` for behaviour changes,
`## Fixed` for bug fixes, `## Removed` for deletions — matching the
[Keep a Changelog](https://keepachangelog.com/) categories.

## Rules

- One fragment per PR. The CI `Changelog fragment` job fails if a PR changes
  shipped behaviour without adding a file here.
- Docs-only changes (README, wiki, `docs/*`) are exempt.
- Never edit `CHANGELOG.md` directly — it is generated from these fragments.
- Do not use bare slugs without a PR number prefix; the release script sorts
  by the leading number to produce a newest-first changelog.
