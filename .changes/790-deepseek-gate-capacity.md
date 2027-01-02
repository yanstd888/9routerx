## Fixed
- DeepSeek web: the per-account concurrency gate now keeps the strictest `maxConcurrency` configured by any connection sharing a credential, instead of the value of whichever connection used the account first.

## Verification
- `TestDeepSeekStealthGateKeepsTheStrictestCapacity` (fails on the previous gate, passes now), `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`.
