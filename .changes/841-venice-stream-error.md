### Fixed
- The venice-free streaming lane now closes a truncated upstream with the gateway's in-band error frame instead of a silent cut: HTTP 200 is committed before the body is read, so the client could not tell a dropped stream from an empty answer (triage finding 350).

### Verification
- `TestStreamVeniceFreeTruncatedUpstreamErrors` and `TestStreamVeniceFreeImmediateReadErrorEmitsInbandError` (red on `main`, green with the fix).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
