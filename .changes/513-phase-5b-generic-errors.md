## Fixed

- Dashboard, batch, usage and multimodal handlers no longer forward raw `err.Error()` text from internal failures to clients. The full cause is logged server-side and the response carries a fixed sentence; HTTP statuses and actionable 4xx validation messages are unchanged.

## Verification

- `go test -count=1 ./...` (all packages ok), including new `TestWriteInternalErrorLogsDetailAndHidesIt`, `TestHandleListAuditLogsHidesRepoError`, `TestHandleListBatchesHidesRepoError`, `TestWriteModelAccessErrorHidesDetail` and `TestForwardMultimodalHidesUpstreamURL`, which assert the internal detail is absent from the response body and present in the server log.
- `go vet ./...` clean; `golangci-lint --new-from-rev=origin/main` reports 0 issues; gosec ratchet at the 652 baseline.
