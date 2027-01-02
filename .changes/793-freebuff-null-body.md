### Fixed
- Freebuff: a literal `null` request body is now rejected with a clean error (`request body must be a JSON object`) instead of panicking with `assignment to entry in nil map`.

### Verification
- `go test ./internal/proxy/executor/ -run TestForwardFreebuff_NullBody -count=1` (regression test; panicked before the fix)
- `go test ./internal/proxy/executor/ -count=1`
- `go vet ./internal/proxy/executor/`
- `golangci-lint run --new-from-rev origin/main ./internal/proxy/executor/...`
