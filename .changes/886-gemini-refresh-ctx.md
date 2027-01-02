### Fixed
- OAuth refresh waiters no longer park on the dedup flight for the full 60s
  timeout after their request goes away: `DedupRefresh` waits via `DoChan`
  and abandons on context cancel while the leader keeps running detached and
  still caches the rotated token. The Gemini-native handler now threads its
  request context into the refresh instead of `context.Background()`.
- Rotated credentials are persisted inside the dedup flight through
  `oauth.Params.Persist`, under the flight's detached context, so canceling a
  request no longer drops a refresh token the provider already rotated. The
  Gemini-native, dashboard probe/usage and AutoClaw callers supply their
  write-back instead of persisting only after the canceled call returns.
- A forced Gemini refresh no longer starts the standard OAuth2 fallback once
  the caller is canceled, and a failed write-back no longer triggers a second
  exchange with the same spent refresh token.

### Verification
- `TestDedupRefreshWaiterAbandonsOnContextCancel` (now cache-isolated and
  joins the leader), `TestRefreshPersistsRotatedTokenAfterCallerCancel`,
  `TestOAuthRefreshPersistsRotatedTokenAfterCallerCancel`;
  `go test ./internal/proxy/oauth/`, full `./internal/handlers/chat`,
  `./internal/handlers/dashboard` and `./internal/proxy/executor` green.
