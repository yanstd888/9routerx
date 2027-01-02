## Fixed

- The keys autoprune sweep no longer deletes disabled connection rows past the TTL: it only counts and logs them for operator review, so a misclassified permanent credential error (401/402/403) stays recoverable by re-enabling instead of destroying the stored credential. The now-dead prune-delete query is removed, and re-enabling a connection clears its disabled marking so a later manual disable cannot inherit a stale `disabledAt`.

## Verification

- `go test -count=1 ./internal/handlers/chat/ ./internal/db/` — `TestCountExpiredDisabledConnectionsKeepsRows` pins row retention for each permanent-error class and marking-clear on re-enable.
