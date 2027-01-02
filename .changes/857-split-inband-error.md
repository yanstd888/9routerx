# Split in-band error frames in the stream content peeker (PR 857)

## Fixed
- `internal/proxy/stream_peeker.go`: a provider-injected error SSE frame split
  across two writes is now detected on the assembled bytes in `writeHeld`. It
  used to complete into a text-less frame that was dropped as a zero-content
  turn, so the client never saw the error frame and the combo retried the next
  member instead of stopping the chain with `ErrStreamingInbandError`.

## Verification
- `TestStreamContentPeeker_SplitInbandErrorFrame` in
  `internal/proxy/stream_peeker_test.go`: splits an error frame at byte 20,
  asserts `ErrStreamingInbandError` (not `ErrStreamingZeroContent`) and that
  the client receives the assembled frame. Red before the fix
  (`got streaming upstream finished without content`), green after.
- `gofmt -l internal/proxy/` clean, `go test ./internal/proxy/ -count=1` pass,
  `go vet ./internal/proxy/` clean.
