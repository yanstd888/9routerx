### Fixed
- Gemini Live STT frame writes now carry a write deadline (the current phase budget, tightened to the caller's deadline), so a peer that stops draining the socket fails the turn instead of blocking the handler goroutine forever.

### Verification
- `TestTranscribeGeminiLive_StalledPeerDoesNotBlockForever`: a stand-in server completes setup then stops reading; 4 MiB of audio with `turn_timeout_ms=300` must return within 5s (red without the fix, green with it).
- `go test ./internal/handlers/media -count=1`
- `go vet ./internal/handlers/media/`
- `golangci-lint run --new-from-rev origin/main ./internal/handlers/media/...` (0 issues)
