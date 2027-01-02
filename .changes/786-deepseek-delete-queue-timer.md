### Fixed
- DeepSeek web session-delete queue re-arms its window timer whenever entries remain after a flush. A timer that fired while another flush was in flight left `q.timer` non-nil, which suppressed re-arming and stranded queued sessions until a size-triggered or direct flush (triage finding 277).

### Verification
- `TestDeepSeekDeleteQueueRearmsAfterTimerFiresDuringFlush` holds a flush on a blocking delete, queues an entry, lets its window timer fire during the flush, and asserts the entry is deleted without another add. It fails before the fix with `session deletes = 1, want 2`.
- `go test ./internal/proxy/executor -count=1`, `go vet ./internal/proxy/executor/`, and `gofmt -l` pass clean.
