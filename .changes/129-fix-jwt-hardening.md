## Fixed
- JWT hardening (F-J1 + F-J3, from the BugHunter pass).
  - **Weak `JWT_SECRET` rejected (F-J1):** an operator-set `JWT_SECRET` shorter than
    128 bits (16 bytes) is ignored and a strong random secret generated instead.
    Before, any non-empty value (`"secret"`, `"123456"`) was used verbatim for HS256
    signing, so a weak secret enabled offline brute-force of a stolen token.
  - **Missing/zero `exp` fails closed (F-J3):** `Verify` previously treated a token
    with no or zero `exp` as never-expiring (`claims.Exp > 0 &&`). It now fails
    closed — a token with no expiry is rejected rather than accepted as
    forever-valid.
- Default behaviour unchanged for a healthy token: `SignWith` always stamps
  `exp = now + TokenTTL` (24h) and the happy path still validates.
## Verification
- Red-first: `TestVerify_MissingExpFailsClosed` failed before the fail-closed fix
  (Verify accepted an exp==0 token); `TestLoadJWTSecret_RejectsWeakSecret` failed
  before the floor existed.
- Healthy token still accepted; expired token still rejected; strong 16+ byte
  secret honoured; existing config + auth suites green.
