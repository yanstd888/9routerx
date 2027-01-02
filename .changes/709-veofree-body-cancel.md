### Fixed
- `veoFreeDo` no longer cancels its timeout context when it returns: the response body is wrapped so the cancel runs on `Close`, keeping `context canceled` from aborting the callers' later body reads while the fetch timeout still bounds the whole exchange.

### Verification
- `go test ./internal/handlers/media/ -run TestVeoFreeBodyReadAfterReturn -count=1` (red on the old code with `context canceled`, green with the fix)
- `go test ./internal/handlers/media -count=1`
- `go vet ./internal/handlers/media/`
- `golangci-lint run --new-from-rev origin/main ./internal/handlers/media/...` (0 issues)
- `gofmt -l internal/handlers/media/` (clean)
