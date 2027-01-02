### Fixed

- The Udio music lane now applies its 300s deadline to every upstream call (generate POST, song poll GET, audio download) instead of only checking it between poll iterations, so a stalled transport can no longer block past the deadline.

### Verification

- `TestUdioHandlerHonorsDeadline` stalls the generate POST and the poll GET in turn and asserts the handler returns within the deadline.
- `go test ./internal/handlers/media -count=1`
- `go vet ./internal/handlers/media/`
