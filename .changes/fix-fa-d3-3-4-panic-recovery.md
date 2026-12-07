## Fixed
- io.Pipe writer goroutines had no panic recovery (D3-FA-3, D3-FA-4).
  A panic in `bedrockStreamToSSE` or `qoderRewindPipe` hangs the pipe reader
  permanently and leaks the goroutine.
## Verification
- Added `defer recover()` that closes the pipe with an error on panic.
- Full executor test suite green.
