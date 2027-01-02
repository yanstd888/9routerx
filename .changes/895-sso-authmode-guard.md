### Fixed

- A stored SSO `authMode` can no longer lock the operator out. This build
  ships only the SSO settings, metadata and connection-test endpoints — no
  OIDC/SAML login flow — so honouring `authMode=sso/oidc/saml` at login
  disabled the only working password form with no replacement path. Now a
  legacy stored SSO mode fails safe to password login, the auth-status
  endpoint reports the effective mode (`password`) so the login page shows
  the working form, and saving a *new* SSO auth mode is refused with a 400
  explaining why. Resubmitting the already-stored value unchanged (the
  profile page round-trips it on every save) does not block unrelated
  settings, and unknown auth modes are rejected.

### Verification

- `go test -count=1 ./internal/handlers/dashboard/ ./internal/middleware/`
  passes, including new `TestHandleUpdateSettings_RejectsSSOAuthMode`,
  `TestLegacySSOStoredMode_LoginPageAndSaves` and the
  `requireApiKey`-never-opens-the-engine pin in `internal/middleware`.
