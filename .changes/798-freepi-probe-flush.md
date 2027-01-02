## Fixed
- FreePI streams flush per chunk again and keep their heartbeats: the 426 version probe now forwards `Flush` to the underlying writer instead of hiding it from the heartbeat writer.

## Verification
- `TestFreepiHeaderProbeForwardsFlush` (fails before the fix, passes after), `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`.
