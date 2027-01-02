### Fixed

- Non-streaming upstream bodies that exceed the size cap now fail with an
  explicit error instead of being silently truncated and forwarded as if
  whole. The shared chat reader (`readUpstreamBody`, used by the JSON,
  Claude-upstream, Gemini native/non-stream and MimoFree paths), the OAuth
  token refresh reader and `proxy.ReadBody` all read cap+1 bytes and reject
  anything past the cap; a body exactly at the cap is still accepted. The
  executor lanes do the same through a shared `readUpstreamBodyCapped`
  helper: Claude Messages non-stream, CodeBuddy non-stream (including its
  sniffed-head document branch) and AutoClaw non-stream.

### Verification

- `go test -count=1 ./internal/auth/ ./internal/handlers/chat/ ./internal/proxy/...`
  passes, including new `TestReadUpstreamBodyOverflowIsError` (cap+1 errors,
  at-cap passes), `TestReadUpstreamBodyCapped`, and oversized-body
  regression tests through the Claude/CodeBuddy/AutoClaw non-stream paths.
