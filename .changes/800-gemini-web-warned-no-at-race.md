## Fixed
- gemini-web: the once-per-session "cookie produced no SNlM0e" warning now uses an atomic compare-and-swap, removing a data race between concurrent turns that share one session (triage 290).

## Verification
- `TestGeminiWebWarnedNoAtIsAtomic` (red before the fix, green after).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
