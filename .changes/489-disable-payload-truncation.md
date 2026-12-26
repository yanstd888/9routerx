## Added

- Request-detail payloads can now be stored untruncated via the default-OFF `disablePayloadTruncation` setting in Settings → Observability & Storage Retention. When enabled, new request-detail rows keep full message text, all messages, and full response content for both success and failure requests; existing rows stay truncated and redaction still applies (#489).

## Verification

- `go test ./internal/db ./internal/handlers/chat ./internal/handlers/dashboard -count=1`
- CI `test` job including Dashboard E2E passed on fork `main` at `facd64d`.
