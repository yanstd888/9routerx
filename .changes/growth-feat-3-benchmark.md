## Added
- `benchmark/README.md`: the public method page for the performance numbers —
  what was measured (throughput, latency p50/p95/p99, memory, binary size,
  startup), the method (mock 5ms upstream, shared SQLite WAL, `hey` + native Go
  runner), how to reproduce (zero-dep `go run ./benchmark/runner.go` and the
  `hey` comparison script), and the limitations (mock upstream = gateway
  overhead, not live-provider latency; one machine, one point in time).
- Token Saver wiki page now links to it so the compression claims point at a
  public method instead of an unsourced percentage.
## Verification
- `benchmark/RESULTS.md` (raw tables) already existed; this adds the front-door
  method page and links it from the wiki. No numbers invented — they live in
  RESULTS.md.
