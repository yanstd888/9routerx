### Fixed

- DSML scrubber counts a closer spelled without its slash as a closer, so prose written after a balanced block is no longer dropped as markup.

### Verification

- `go test ./internal/proxy/executor/ -count=1`
- `go vet ./internal/proxy/executor/`
- `gofmt -l internal/proxy/executor/`
