### Fixed

- The Headroom dashboard proxy no longer forwards the client's `Accept-Encoding`; a compressed dashboard HTML is now decompressed by the transport before `RewriteDashboardHTML` runs, so the rewritten page matches the response encoding.

### Verification

- `TestHeadroomProxyRewritesCompressedDashboardHTML` (gzip upstream + `Accept-Encoding: br` client) fails before the fix and passes after.
- `go test ./internal/handlers/media -count=1`
- `go vet ./internal/handlers/media/`
- `golangci-lint run --new-from-rev origin/main ./internal/handlers/media/...`
