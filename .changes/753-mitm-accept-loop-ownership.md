### Fixed
- The MITM accept loop now owns its listener and done channel per server run.
  The running check, `WaitGroup.Add` and active-connection insertion happen
  under the server mutex, so `Stop` cannot `Wait` before an in-flight `Add`; a
  loop from a replaced listener exits instead of spinning; and `Stop` joins the
  loop so a fast Stop-then-Start leaves exactly one.

### Verification
- Added `TestStartStopStress` (skipped when 127.0.0.1:443 is unavailable).
- `go test ./internal/mitm -count=1` and `go vet ./internal/mitm/` pass.
