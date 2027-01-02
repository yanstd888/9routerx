## Fixed
- Google AI plan streaming no longer loses the first chunk when the first token arrives after the head-buffer timeout: the timed-out head read hands its result to the stream instead of leaving an orphan reader on the same pipe.

## Verification
- `TestGaipReadBoundedTimeoutKeepsTheNextChunk` (red before the fix: `assignment mismatch: 3 variables but gaipReadBounded returns 2 values`).
- `gofmt -l` clean, `go vet ./internal/proxy/executor/`, `go test ./internal/proxy/executor/ -count=1`.
