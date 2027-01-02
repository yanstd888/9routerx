### Fixed

- Freebuff session status: an upstream 5xx/429 was answered as HTTP 200 `{"status":"none"}`, the same shape as "no seat", and cleared the connection's assigned model. It now returns 502 with an error payload and leaves the model untouched, so the dashboard shows the outage instead of an empty session.

### Verification

- `go test ./internal/handlers/oauth -run TestHandleFreebuffSessionStatus -count=1` (upstream 503 → 502, `freebuffModel` kept)
- `go test ./internal/handlers/oauth -count=1`, `go vet ./internal/handlers/oauth/`
