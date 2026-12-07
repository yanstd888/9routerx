## Fixed
- Duplicate `Register("arcee-ai", ...)` in init.go (D10-FA-1). Same map key
  written twice — only the last write wins, so the first line is dead code
  and any future divergence between the two factory closures is silently ignored.
## Verification
- `go build ./...` clean; full executor test suite green.
- grep confirms `arcee-ai` now registered exactly once.
