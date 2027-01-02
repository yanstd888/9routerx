### Fixed
- Headroom detection now receives the request context and bounds `which/where` and Python probes with it, short-circuits Python detection when the `headroom` binary is absent so no pip probes are spawned, and reuses an already-located binary instead of re-running discovery.

### Verification
- `go test ./internal/headroom -count=1`
- `go test ./internal/headroom -run 'TestAbsentHeadroomSkipsPythonProbe|TestFindHeadroomBinaryPassesContext' -v -count=1`
- `go vet ./internal/headroom/`
