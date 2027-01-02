## Fixed
- Annotate `GoogleAiPlanClientSecretEnv` with `#nosec G101`: the constant holds an environment variable name, not a credential, so the gosec ratchet count returns to the 652 baseline.

## Verification
- `GOOS=linux gosec ./internal/proxy/oauth/` reports one fewer G101 finding
- `go test ./internal/proxy/oauth/ -run GoogleAiPlan -count=1`
