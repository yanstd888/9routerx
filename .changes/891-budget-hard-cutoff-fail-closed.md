## Fixed

- A per-key budget with a hard cutoff now fails closed when the spend ledger cannot be read: the request is refused with 503 `budget unavailable, try again` instead of being served as if spend were zero, consistent with the combo budget gate. A soft (alert-only) ceiling still serves with a warning, since the operator asked to be told, not cut off.

## Verification

- `go test ./internal/middleware/` — `TestBudgetReadFailureHardCutoffFailsClosed` and `TestBudgetReadFailureSoftCeilingServes` pass.
