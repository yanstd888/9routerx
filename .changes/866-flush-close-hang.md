## Fixed
- `securitylog.Recorder.Flush` no longer hangs after `Close`: it returns `securitylog recorder closed` when the worker has stopped, both while sending its ack and while waiting for it (triage 385).

## Verification
- `TestRecorderFlushAfterCloseReturnsError`, `TestRecorderFlushUnblockedWhenAckAbandoned`, `TestRecorderFlushRacingCloseAlwaysReturns` in `internal/securitylog/recorder_test.go` (all hang on origin/main, pass with the fix).
- `go vet ./internal/securitylog/`, `go test ./internal/securitylog/ -count=1`.
