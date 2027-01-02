### Fixed

- SSE scanning no longer joins corrupted `data:` lines: each line is copied out of the reused `bufio.Scanner` buffer before being held for a multi-line event.

### Verification

- `go test ./internal/proxy/ -count=1`
- `go vet ./internal/proxy/`
- `TestScanStreamEvents_MultiLinePayloadSurvivesBufferReuse` fails on `origin/main` with `joined payload diverges at byte 0`
