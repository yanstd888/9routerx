## Fixed
- Zed LLM token cache served an already-expired JWT for the 60-second skew window: `zedTokenExpiry` returned `now+skew` instead of the token's own `exp`, so `ZedLLMToken` treated a dead token as valid (triage #247). The expiry is now `exp` minus the skew, and an already-expired mint is not cached at all.

## Verification
- `go test ./internal/providers/` — `TestZedLLMTokenRemintsExpiredToken` (JWT `exp` one minute ago is minted twice) fails against the previous code with `mints = 1, want 2`; `TestZedTokenExpiry` asserts the real expiry minus skew.
