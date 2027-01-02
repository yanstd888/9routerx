## Fixed
- GHE Copilot Responses streaming now treats `response.incomplete` as a terminal event, so a turn the upstream truncated (max output tokens or content filter) no longer ends in a 502 and its usage is recorded.

## Verification
- `go test ./internal/proxy/executor -count=1` (`TestGHENativeResponsesStreamAcceptsIncomplete`, `TestGHENativeResponsesStreamRejectsMissingTerminal`).
