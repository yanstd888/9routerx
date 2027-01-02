## Fixed
- Interrupt a parked stream peek read when the caller's context is canceled, so `PeekFirstStreamEvent` no longer blocks on a stalled upstream before headers are written.

## Verification
- `TestPeekFirstStreamEvent_CancelsAParkedRead` fails on `origin/main` and passes with the fix; `go test ./internal/proxy -count=1` and `go vet ./internal/proxy/` are clean.
