### Fixed
- `RepoStore.DisabledModels` now returns a decode error for a malformed
  disabled-model row instead of treating it as an empty list. Callers
  read-modify-write, so the empty read used to drop every other disabled model
  on the next save.

### Verification
- Added `TestRepoStoreDisabledModelsRejectsMalformed`; against the old code it
  reports `malformed = ([], nil), want an error`.
- `go test ./internal/modelhealth -count=1` and
  `go vet ./internal/modelhealth/` pass.
