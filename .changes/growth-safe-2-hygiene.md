## Added
- Changelog-fragment job now carries a GA-2 hygiene guard: it warns when a PR
  diff contains a local task/report file, a log/tmp artifact, build output
  (node_modules, web/dist, _site, .render), or a screenshot/binary outside a
  tracked asset dir (docs/, web/public/, site/).
## Notes
- Advisory (WARN), not a hard block, so a legitimate generated file can be
  force-added after review. Prevents the CRLF-flip / scratch-file class of
  accident riding a PR into the repo.
- EOL guard already exists: `.gitattributes` has `* text=auto eol=lf`.
## Verification
- `python -c "import yaml; yaml.safe_load(...)"` parses; the guard reuses the
  existing `CHANGED` file list from the same job (no new checkout).
