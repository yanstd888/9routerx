## Fixed
- Clicking "Show all N providers" on the API-key section did nothing. The
  provider registry had 13 entries (Nabh, Gizmo, Nutrient, …) with an empty `ID`
  while the map key was valid. Those were served as duplicate empty ids, so when
  the section expanded past its first page Svelte threw
  `each_key_duplicate` and the list never expanded.
- `GetCatalogByCategory` now derives `ID` from the registry map key whenever an
  entry leaves it empty, so every catalog entry has a stable key.
## Verification
- Reproduced on a sandbox gateway (fresh DB, :20141): before the fix the click
  threw `each_key_duplicate` and the list stayed collapsed; after, the page error
  is empty and the API-key grid expands. 8 empty-id entries (Nabh, Gizmo,
  Nutrient, …) now render with their real ids.
- `go build ./...` exit 0; `go test ./internal/providers/` passes.
