## Fixed

- Chat/combo streaming now treats an in-band SSE error received before any content as a retryable upstream failure: the error frame is withheld, another key is retried, and the next combo member serves the turn instead of the error being relayed as a completed response. The executor SSE lane peeks for the same error before committing headers; errors after content keep the existing relay behavior.

## Verification

- `go test ./... -count=1`
- `go test -tags integration -run TestComboSkipsInbandErrorOnRetry ./internal/integration`
- `golangci-lint run --new-from-rev="$(git merge-base origin/main HEAD)" ./...`
