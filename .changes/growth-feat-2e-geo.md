## Added
- `docs/GEO-PROMPTS.md`: a fixed set of 10 AI-answer prompts (8 EN, 2 ID) that
  map to site pages, plus a monthly run table and the 90-day plan. One table so
  monthly runs are comparable.
## Scope note (i18n /id/)
The Pages pipeline renders only flat `wiki/*.md` files (slug = filename); it has
no sub-path support, so a Bahasa Indonesia page set under `/id/` would need new
sitegen routing. Per the task's "no new infrastructure" constraint, that half is
deferred and recorded in the report rather than built here. GEO-PROMPTS.md is a
plain docs file, which the pipeline already handles.
## Verification
- `go run ./tools/sitegen -out /tmp/_site_gf2e` exit 0 (docs/ files do not
  affect the site build).
