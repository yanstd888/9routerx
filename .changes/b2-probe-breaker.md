---
bump: patch
---
fix(resilience): keep dashboard probes out of the provider breaker

A model check runs through the real chat lane, so it was both refused by an
open provider breaker and able to open one: checking many models of a provider
in bulk could 503 the next check of a healthy model (and healthy production
traffic) for the whole reset timeout. Probe requests now skip the breaker on
admission and reporting while still taking the account semaphore; production
traffic keeps the breaker exactly as before. The 503 message now names the
reason (provider circuit breaker vs account concurrency limit) and the retry
hint instead of a bare "provider temporarily unavailable".

If the account queue fills or the wait expires, a model re-check tries the
next eligible account. When no call can go out, the dashboard marks the
model untested and suggests retrying when a slot opens. A real upstream
failure still identifies the account that returned it.
