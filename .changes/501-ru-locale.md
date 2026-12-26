### Added
- Russian (`ru`) dashboard locale (#488): `web/src/locales/ru.json` (1525 keys, parity with `id.json`), registered in `web/src/lib/i18n.svelte.ts`, Russian docs under `docs/i18n/ru/`, linked from the README language selector.

### Verification
- `bun test src scripts` — 1034 pass, 0 fail.
- `bun run check:svelte` — 0 errors, 39 warnings (existing baseline).
- Key parity vs `web/src/locales/id.json`: 0 missing, 0 extra, 0 empty.
