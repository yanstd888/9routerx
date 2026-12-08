## Added
- `tools/sitegen/counts.json`: a committed snapshot of every generated
  provider/free-model count (providers total/categories, free models/providers,
  keyless), produced by `go run ./tools/sitegen/providercount`.
- `TestDocsCountsMatchSource` (`tools/sitegen/providercount`): fails when a
  README `GEN:PROVIDERCOUNT` span or `counts.json` no longer matches the live
  provider registry. This is the red-first guard against the "248 vs 227" class
  of documented-number drift.
## Changed
- `providercount` now also emits freeModels/freeProviders/keyless from the live
  free catalog, so one tool is the source for every generated number.
## Verification
- Mutation-tested: corrupting a README marker (395→999) turns the test RED
  ("README total = 999, but the provider registry says 395"); restoring it is
  GREEN. Runs under the existing `go test ./...` (test + race jobs), so no new
  CI job was needed.
