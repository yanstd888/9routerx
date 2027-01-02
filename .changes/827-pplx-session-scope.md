## Fixed
- Perplexity web continuation cache is now scoped to the caller's credential and system prompt, and uses a SHA-256 key, so callers sharing a prompt prefix can no longer continue each other's backend session.

## Verification
- `TestPerplexityWebSessionNotSharedAcrossCredentials` (reuses the continuation for the same credential, starts clean for a different credential or system prompt).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
