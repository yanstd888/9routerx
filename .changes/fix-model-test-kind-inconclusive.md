## Fixed
- Model probe picked the wrong upstream endpoint. The backend dispatches on
  `kind`, but every model-test call site omitted it, so System One and media
  models were sent down /v1/chat/completions and rejected with their own 500.
  The row's `kind` is now looked up and passed through (`ProviderDetailView`).
- A 499/504 probe that returns no body was reported as a hard failure the UI
  painted red. It is inconclusive (the upstream hung, the proxy cut it off), so
  it now reports ok + an "inconclusive" note and the SPA surfaces it as
  "unverified" instead of a red badge.
- "Test all" probed models in a tight burst with no pacing, tripping per-minute
  quotas on metered providers (a wall of errors that were our pacing, not the
  models failing). Added a small pause between probes.
