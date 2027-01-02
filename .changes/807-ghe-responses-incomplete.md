## Fixed
- GHE Copilot non-stream Responses requests no longer fail with 502 when the upstream turn ends with `response.incomplete` (e.g. `max_output_tokens` or `content_filter` truncation); the final response object is returned like `response.completed`.

## Verification
- `TestGHEResponsesIncompleteIsTerminal` in `internal/proxy/executor` (red before the fix: 502 `upstream event stream carried no completion chunk`; green after: 200 with the response JSON).
- `go test ./internal/proxy/executor -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
