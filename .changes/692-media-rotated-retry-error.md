### Fixed
- The opencode free-tier session rotation in the media/systemone lane no longer reuses the already-closed first response when the rotated retry fails at the transport layer: the retry error is returned and the handler answers 502 instead of passing the stale refusal through as an empty upstream answer.

### Verification
- `TestForwardSystemoneOpencodeRotatedRetryTransportErrorReturns502`: first attempt 429 `FreeUsageLimitError`, retry connection reset -> 502.
- `go test ./internal/handlers/media -count=1` and `go vet ./internal/handlers/media/`.
