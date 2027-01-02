## Fixed
- Burn-in protection now gates account selection: a connection in rescue (or outside its heal throttle) is skipped before a request is sent, so the state machine's transitions and entry expiry actually run (triage 375).

## Verification
- `go test ./internal/resilience ./internal/handlers/chat -count=1`
- `go vet ./internal/resilience/ ./internal/handlers/chat/`
