### Fixed
- `HandleCodex` now recognizes an SSE response whose Content-Type carries
  parameters (`text/event-stream; charset=utf-8`). The exact-equality check
  fell through to `PipeJSON`, which buffered the stream.

### Verification
- Added `TestHandleCodex_StreamContentTypeWithCharset`; against the old check
  the response is served as `application/json`.
- `go test ./internal/mitm/handlers -count=1` and
  `go vet ./internal/mitm/handlers/` pass.
