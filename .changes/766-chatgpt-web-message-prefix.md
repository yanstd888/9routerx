### Fixed
- ChatGPT Web streaming no longer shares one prefix length across all SSE message events: non-assistant messages (user echo, tool output) are skipped and the prefix restarts when the message id changes, so assistant text is delivered instead of being dropped after a longer user echo.

### Verification
- `go test ./internal/proxy/executor/ -run TestChatGPTWebStreamSkipsUserEchoAndResetsPerMessage -count=1`
- `go test ./internal/proxy/executor/ -count=1`
- `go vet ./internal/proxy/executor/`
