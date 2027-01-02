## Fixed
- Google AI Ultra plan token refresh now reads `GOOGLE_AI_PLAN_OAUTH_CLIENT_ID` / `GOOGLE_AI_PLAN_OAUTH_CLIENT_SECRET` like the sign-in handler, instead of resolving an empty client from `KnownOAuthConfigs`.

## Verification
- `TestGoogleAiPlanClientConfigUsesEnvOverrides`, `TestGoogleAiPlanClientConfigFallsBackToKnownConfig`
- `go test ./internal/proxy/oauth/ -count=1`, `go vet ./internal/proxy/oauth/`
