## Fixed
- `internal/db` reorder tests no longer depend on the wall clock: the seeded pool gets one pinned `updatedAt`, so tied priorities keep a stable order instead of flipping when seeding straddles a second boundary (the race-detector flake seen on #831).

## Verification
- Temporary probe reproduced `[b c a]` by skewing one row's `updatedAt`; with the pinned timestamp the pool stays `[b a c]`.
- `go test ./internal/db -run TestReorderProviderConnections -count=50`, `go vet ./internal/db/`, `gofmt -l` clean.
