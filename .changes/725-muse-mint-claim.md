### Fixed

- `internal/handlers/oauth/muse_device.go`: the Muse device-code poll claims its key-mint attempt with `CompareAndSwap` before minting instead of a load-then-store, so concurrent polls of one device code can no longer mint past `musePendingMintMaxTries`, and a store can no longer resurrect an entry another poll deleted and restart its retry budget. The expiry read uses `CompareAndDelete` for the same reason.

### Verification

- New tests `TestMusePendingMintClaim_oneMintAtCap` (8 concurrent claims at the retry cap yield exactly one mint), `TestMusePendingMintClaim_noResurrect` (a reused-token claim against a deleted entry stores nothing) and `TestMusePendingMintClaim_countsFreshExchange`.
- `go test ./internal/handlers/oauth -run TestMuse -count=1` passes; `go vet ./internal/handlers/oauth/` and `gofmt` are clean.
