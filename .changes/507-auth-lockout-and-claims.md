## Fixed

- `internal/handlers/dashboard/auth.go`: a TOTP prompt (correct password, no code) clears the reserved login attempt with `auth.RecordLoginSuccess`, and a wrong TOTP code is no longer recorded a second time on top of the reservation. One wrong code now costs exactly one attempt, so the five-attempt lockout is reached on the fifth code instead of the third.
- `internal/auth/session.go`: `decodeClaims` rejects a missing or zero `exp` (`claims.Exp <= 0`), matching `Verify`, so `SessionClaimSet` no longer returns identity claims for a token the session gate refuses.

## Verification

- `TestHandleAuthLoginTOTP_FiveWrongCodesLockout` (`internal/handlers/dashboard/totp_login_test.go`): prompt leaves five attempts, four wrong codes answer 401 and the fifth answers 429.
- `TestDecodeClaimsRejectsMissingExp` (`internal/auth/session_test.go`): a signed token with `exp=0` is refused by `Verify` and `decodeClaims`.
- `go vet ./...`, `go test -count=1 ./internal/auth ./internal/handlers/dashboard`, `golangci-lint run --new-from-rev=origin/main ./...` -> all pass.
