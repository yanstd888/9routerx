## Fixed
- venice-free token pool no longer holds its mutex across the attestation mint HTTP call; concurrent requests coalesce on one mint instead of serializing behind it.

## Verification
- `TestVeniceTokenPoolMintDoesNotHoldLock` (red before the fix: `take held the pool mutex across the mint network call`).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
