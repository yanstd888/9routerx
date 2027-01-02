## Fixed
- Meta AI web WebSocket streaming no longer duplicates text when a full snapshot rewrites the accumulated answer, or when a response carries more than one text-bearing section.

## Verification
- `TestMetaWSAccumulateFullSnapshots` in `internal/proxy/executor/meta_web_ws_test.go` (fails on the previous parser with `joined deltas = "HelloHi", want "Hi"`).
- `gofmt -l` clean; `go vet ./internal/proxy/executor/`; `go test ./internal/proxy/executor/ -count=1`.
