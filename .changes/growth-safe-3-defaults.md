## Added
- `TestServer_SecureByDefault` (`internal/app`): red-first guard locking the two
  settings that decide whether a fresh gateway is reachable from the network —
  the empty-Host → loopback (127.0.0.1) mapping, and
  `ENABLE_WEB_EXECUTORS=false`.
## Verification
- Mutation-tested: flipping the web-executors default to true turns the test RED
  ("EnableWebExecutors = true by default…"); restoring it is GREEN.
- Loopback mapping mirrors `ProvideServer` (internal/app/server.go:99); the
  web-executors default is `false` (internal/config/config.go:72).
## Not done here (owner decision)
A **forced password change on first login** would change the production auth
flow that bing.ai.id runs on. The task file flags touching that without a
compat note as out of bounds, so it is recorded as an owner decision rather
than implemented silently. The existing guards already in place: remote access
rejects the default password (fresh-install takeover guard,
CVE-2026-56679) and `JWT_SECRET` has a 128-bit floor (F-J1).
