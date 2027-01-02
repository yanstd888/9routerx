## Fixed
- ACP streaming leaked the turn goroutine and the ACP subprocess when the client disconnected mid-stream: `acpStream` never closed the pipe read end, so the turn stayed blocked in a pipe write holding `writeMu` and the deferred ACP client close never ran.

## Verification
- `TestACPStreamUnblocksTurnOnClientWriteError` (internal/proxy/executor) fails on main with "turn goroutine still blocked writing to the ACP pipe after the client stream ended" and passes with the fix.
- `gofmt -l` clean, `go vet ./internal/proxy/executor/` clean, `go test ./internal/proxy/executor/ -count=1` passes.
