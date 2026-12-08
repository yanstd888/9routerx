# 9RouterX Benchmarks
How 9RouterX's performance numbers were produced, and how to reproduce them.
This is the method page behind any "faster / lighter" claim made elsewhere — a
claim without a run behind it should not be repeated.
**Current published run:** Go proxy vs the legacy Next.js 9Router, mock
OpenAI-compatible upstream, `hey` + the native Go runner. Results and raw tables
are in [RESULTS.md](RESULTS.md).
## What was measured
- **Throughput** (peak RPS) and **latency** (avg / p50 / p95 / p99) across
  concurrency levels 1, 5, 10, 25, 50, 100.
- **Streaming and non-streaming** `/v1/chat/completions`.
- **Memory** (RSS) and **binary size** and **startup time**.
## Method
- **Upstream:** a mock OpenAI-compatible server with 5ms simulated latency
  (`mock_upstream.go`), so results are reproducible without a real provider.
- **Shared state:** both servers use the same SQLite database (WAL mode) for
  auth and model resolution, so the comparison is not a database artifact.
- **Tooling:** `hey` for the shell comparison, and a zero-dependency native Go
  runner (`runner.go`).
- **Not a live-provider test.** A live run measures the upstream as much as the
  gateway, so it is deliberately excluded from the headline numbers. There is a
  separate `live_provider_smoke.py` for a functional smoke, not for performance.
## How to reproduce
The zero-dependency path (no `hey`, no Node.js build needed):
```bash
go run ./benchmark/runner.go
```
The `hey` comparison (spins up mock upstream, temp DB, both servers):
```bash
bash benchmark/run_comparison.sh
```
Full command-by-command reproduction is in
[RESULTS.md → How to Reproduce](RESULTS.md#how-to-reproduce).
## Limitations
- A mock upstream measures the gateway's overhead, not real provider latency.
  Real-world end-to-end latency is dominated by the upstream.
- The comparison target is the legacy Next.js 9Router on one machine at one
  point in time; treat the ratios as indicative, not a contract.
- No GPU / model inference time is included — the upstream returns immediately.
## Related
- [Architecture](../wiki/architecture.html) — the runtime layout being measured.
- [Token Saver](../wiki/token-saver.html) — the compression suite; savings there
  are workload-dependent and should be measured on your own traffic.
