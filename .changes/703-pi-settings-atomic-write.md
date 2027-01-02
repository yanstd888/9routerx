### Fixed

- Pi `models.json` is written atomically: a 0600 temp file in the same directory is written, closed and renamed over the target. A crash or short write no longer leaves a truncated config, and the post-write chmod that could fail after the file had already changed is gone.

### Verification

- `go test ./internal/handlers/media -run 'TestWritePiConfig' -count=1`
- `go test ./internal/handlers/media -count=1`
- `go vet ./internal/handlers/media/`
