## Fixed
- Changelog fragment naming convention (D9-FA-9). release.yml sorts fragments
  by leading number (`cut -d- -f1 | sort -rn`) but existing fragments used bare
  slugs (`fix-*.md`) that sort as text `0`. Renamed to match the documented
  `<pr-number>-<slug>.md` convention using actual PR numbers.
## Verification
- `ls .changes/` shows all fragments now carry a numeric PR prefix.
- release.yml newest-first sort will now work correctly.
