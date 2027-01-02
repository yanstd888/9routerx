### Fixed
- GitHub Copilot Claude Messages requests (`ForwardGithubClaudeMessages`) now normalize Copilot's 400 `invalid_request_body` context-overflow error into `context_length_exceeded`, matching the Responses and OpenAI sibling paths (triage finding 298).

### Verification
- `TestForwardGithubClaudeMessagesContextOverflowNormalization` (red on `main`: `expected code "context_length_exceeded", got "invalid_request_body"`; green with the fix).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
