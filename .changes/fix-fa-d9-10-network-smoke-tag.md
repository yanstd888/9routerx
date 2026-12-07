## Fixed
- network-smoke.yml ran `go test -tags=network ./...` but zero files carry
  `//go:build network`. The job compiled an empty build and green-lit a smoke
  suite that never ran (D9-FA-10).
## Verification
- Switched to `-tags=integration ./internal/integration/` which targets the
  255-test real-router + real-DB suite that actually exists and runs in CI.
