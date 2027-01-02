### Fixed
- Freebuff session switch: a 401/403 from the upstream session lookup is now reported as a refused credential (401, sign in again or add another account) instead of being treated as "no seat held" and surfacing a generic 502; only a 404 still means no seat.

### Verification
- `go test ./internal/handlers/oauth -run TestHandleFreebuffSessionSwitch -count=1`
- `ROUTERX_BLOCK_NET=1 go test ./internal/handlers/oauth -count=1`
- `go vet ./internal/handlers/oauth/`
- `golangci-lint run --new-from-rev origin/main ./internal/handlers/oauth/...`
