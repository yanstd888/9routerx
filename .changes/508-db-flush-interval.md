## Fixed

- `internal/db/apikeys_usage.go` + `internal/db/repos.go` + `internal/app/server.go`: the unused `apiKeyUsageFlushInterval` constant is now the exported `db.ApiKeyUsageFlushInterval` used by the background flush ticker, and the never-read `apiKeyUsageLastFlush` field (with its two writes and stale comments) is removed. The interval is still one second; no behavior change.

## Verification

- `golangci-lint run --new-from-rev=origin/main ./...` -> 0 issues (previously `const apiKeyUsageFlushInterval is unused`).
- `go vet ./...` and `go test -count=1 ./internal/db ./internal/app` -> pass.
