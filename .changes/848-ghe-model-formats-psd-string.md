## Fixed
- GHE Copilot model-format updates no longer fail with `GHE connection metadata missing` when a connection stores the legacy JSON-string form of `providerSpecificData`; the update now goes through the shared `MergeProviderSpecificData` normalizer.

## Verification
- `TestStoreGHEModelFormatsLegacyStringPSD` stores `providerSpecificData` as a JSON string and asserts the update succeeds, preserves existing fields and writes `gheModelFormats`.
- `gofmt -l` clean, `go test ./internal/proxy/oauth -count=1`, `go vet ./internal/proxy/oauth/`.
