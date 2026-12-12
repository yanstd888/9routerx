---
bump: patch
---
fix(oauth): hand waiters the flight result and keep a token on transient refresh failures

- RunRefresh now collapses concurrent callers onto one in-flight exchange
  through a waiter channel: every waiter receives that call's token/error
  instead of a slot value left over from an earlier attempt, and a later
  caller re-evaluates needsFn instead of being served a stale token forever.
- Kiro refresh keeps the current access token when the request fails at the
  network, read or parse stage (upstream decolua/9router#df51ed77): those
  say nothing about the grant, so the account is not retired. HTTP refusals
  still surface as OAuthRefreshError.
