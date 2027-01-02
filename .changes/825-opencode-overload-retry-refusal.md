## Fixed
- OpenCode overload retry loop now lifts every 403/429 response from `refusedResponseToError` into an error before the overload check (triage finding 327). A non-free-tier 403 (e.g. `insufficient credit`) received during an overload retry was falling through `overloadResponseToError` and returned as a successful response with an already-consumed body; it now surfaces as the upstream error with its status and body preserved.

## Verification
- `TestForwardOpenCodeOverloadRetryReportsForbiddenRefusal` (red on `main`, green with the fix).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
