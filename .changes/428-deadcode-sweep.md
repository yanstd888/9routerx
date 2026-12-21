## Removed
- Removed 80 unreachable functions across 53 files (844 deletions) reported by `deadcode -test ./...`, including unused backup scheduler wrappers, observ package-level wrappers, Windows handoff stubs, unused Bedrock decode helpers, unused SSE heartbeat constructors, duplicate attribution canaries, and unused test helpers.
- Kept the 6 protected entries (`StatusWriter.WriteHeader`, `daemonPID`, `portFromConfig`, `readPointer`, `sameExe`, `alive`) and `ResetLoopForTest`, which is used by the integration-tagged `internal/integration/modelhealth_operator_test.go`.

## Verification
- `deadcode -test ./...`: 87 entries before, 7 after (6 protected + `ResetLoopForTest`).
- `go build ./...`, `go vet ./...`, and `go test -count=1 ./...` exit 0.
- `GOOS=linux` and `GOOS=darwin` `go build ./...` exit 0; `go vet -tags=integration ./...` exit 0.
- `golangci-lint run --new-from-rev origin/main ./...` reports 0 issues.
