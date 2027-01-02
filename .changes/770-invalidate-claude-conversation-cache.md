## Fixed

- The claude-web conversation cache is invalidated as soon as a conversation is queued for deletion, so later turns create a fresh conversation instead of appending to one that is about to be deleted. The cache key now also includes the organization id and cookie, so a rotated cookie or a different organization cannot reuse another account's conversation.

## Verification

- `go test ./internal/proxy/executor -count=1` (includes the new `TestClaudeWebConversationCacheInvalidatedOnDelete` regression test)
- `go vet ./internal/proxy/executor/`
