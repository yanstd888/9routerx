## Fixed
- Codex-only routing dropped single-digit GPT variants (`gpt-5.2`, `gpt-6.1`) because the slug guard was one byte too strict.
- Adopting a required Claude Code version compared versions lexicographically, so `2.10.0` never replaced `2.9.5`.
- The autoprune sweep only logged expired connections instead of deleting them past the TTL.
- GLM OAuth treated numeric envelope error codes (e.g. `3004`) as success.
- PKCE `code_verifier` came from a non-crypto random string; it now uses crypto/rand with the RFC 7636 length and charset.
- The usage chart cache key ignored the selected window, so 7d and 30d shared one entry.
- The usage window cache kept spend from rows deleted by ledger pruning; a prune epoch now forces a rebuild.

## Verification
- `go test ./...`, `go vet ./...`, `golangci-lint --new-from-rev=origin/main` (0 issues), gosec ratchet at baseline 652.
- Regression tests: `TestPruneExpiredConnections`, `TestPKCECodeVerifier`, `TestGLMSuccessCode`, `TestUsageChartCacheKeyIncludesWindow`, `TestUsageWindowCache_PruneRebuilds`, `TestAdoptRequiredClaudeCodeVersion`, codex slug table.
