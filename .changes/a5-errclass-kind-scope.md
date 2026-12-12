---
bump: patch
---
fix(providers): report what an upstream error is, not only how long to back off

ErrorClassification now carries Kind and Scope, aligned with 9router-go's
errclass vocabulary: what failed (auth, rate limit, quota exhausted, upstream,
timeout, bad request, context window, content filter, model unavailable) and
the narrowest resource it implicates (request, model, account, provider).
The cooldown verdict and ShouldFallback are unchanged; the vocabulary is
additive so routing, health and telemetry can branch on the reason instead of
re-parsing provider prose.
