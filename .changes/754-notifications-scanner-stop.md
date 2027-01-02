### Fixed
- `ConditionScanner.Stop` is now safe before `Start` and safe to call twice:
  the background scan owns a cancellable context, so an in-flight scan returns
  on Stop, and the stop path is guarded by a started flag and `sync.Once`
  instead of closing the channel unconditionally.

### Verification
- Added `TestStopBeforeStartAndTwice`; against the old code the first Stop
  never returns and the second panics.
- `go test ./internal/notifications -count=1` and
  `go vet ./internal/notifications/` pass.
