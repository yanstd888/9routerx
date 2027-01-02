## Fixed
- WorkBuddy tool parameters now get both the schema fit (`\0` pattern, tuple `items`) and the shape fit (type/required/enum/slots). The `||` between the two passes short-circuited, so a schema change skipped the shape fix.

## Verification
- `TestWorkbuddyFitsSchemaAndShape` feeds parameters needing both fixes and asserts both are applied. It fails on `origin/main` (`mode type = bogus, want it dropped by the shape fix`) and passes with the fix.
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
