## Fixed
- Codex reactive auto-ping no longer loses a slid reset window when a ping gate (zero usage, blocking quota, minimum interval, dedup) skips a tick: the reset baseline advances only after a ping is sent.

## Verification
- `go test ./internal/schedule/ -count=1` (regression: `TestCodexReactiveAutoPingTableDriven/gated_tick_does_not_consume_the_reset_slide`, red before the fix)
- `go vet ./internal/schedule/`
