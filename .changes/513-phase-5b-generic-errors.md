## Fixed

- Dashboard, batch, usage and multimodal handlers no longer forward raw `err.Error()` text from internal failures to clients. The full cause is logged server-side and the response carries a fixed sentence; actionable 4xx validation messages are unchanged.
- Intentional status changes: audit-clear repository failures now answer 500 instead of 400; settings rollback answers 404 for a missing history entry, 400 for a credential key or an unrestorable (truncated) legacy value, and 500 for an internal failure.
- The served media path (`forwardMediaRequest`) and multipart parsing keep their actionable client messages: the resolver answers a fixed sentence, while `http.ErrMissingBoundary` / `http.ErrNotMultipart` are still named. Error values in structured logs are stringified, so `LOG_FORMAT=json` stays valid JSON.

## Verification

- `go test -count=1 ./...` (all packages ok), including new `TestWriteInternalErrorLogsDetailAndHidesIt`, `TestHandleListAuditLogsHidesRepoError`, `TestHandleListBatchesHidesRepoError`, `TestWriteModelAccessErrorHidesDetail`, `TestForwardMultimodalHidesUpstreamURL`, `TestJSONLogOutputWithErrorValue`, `TestHandleCreateFileKeepsMultipartValidation` and the truncated-history rollback assertion in `TestSettingsHistoryMasksTOTPAndTunnelSecrets`, which assert the internal detail is absent from the response body and present in the server log.
- `go vet ./...` clean; `golangci-lint --new-from-rev=origin/main` reports 0 issues; gosec ratchet at the 652 baseline.
