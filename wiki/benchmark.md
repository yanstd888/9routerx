---
title: Gateway benchmark
order: 27
section: Under the Hood
---
# Gateway benchmark and performance audit

Two different measurements live here. The **in-process audit** is the current
one: it times 9RouterX's own request, stream, admission, storage and startup
paths on a fixed host. The **gateway comparison** is a historical,
cross-product run from 2026-12-16 against 9RouterX 1.8.4, kept for context and
not comparable with the audit.

## In-process performance audit (2027-01-01)

Measured on `main` at `941a92a7` (VERSION 1.14.0, `v1.14.0-561-g941a92a7`) with
an external, uncommitted integration/perf harness (method and every number are
in the tables below), then repeated. Key items were run a third time in a
separate worktree at the same commit; the agreement table below is that third
run against the first two.

**Overall verdict: HEALTHY on the request/stream path, WARY overall.** Two
measured items are BAD: the `caveman` token saver, and stream peek holding the
first client byte for 5114.79 ms on a pathological 100 ms-drip upstream. Large
bodies are the other watch item.

Hardware and setup: AMD Ryzen 5 7600X (6C/12T), 47.15 GB RAM, Windows 11,
go1.27.5 windows/amd64, `CGO_ENABLED=0`, no gcc (`go test -race` not runnable),
`ulimit -n` 3200, SQLite (modernc, pure Go) in WAL mode, local `httptest`
upstreams only, dummy keys. No provider or account was contacted.

### Ranked by measured cost, slowest first

| # | Area | Measurement | Result | Verdict |
|---|---|---|---|---|
| 1 | Token saver | `caveman` on, 1 MB body | p50 **493.00 ms** (third run 497.90) | **BAD** |
| 2 | Stream peek | keep-alive preamble, 100 ms drip | **5114.79 ms** held before first client byte | **BAD** (pathological upstream only) |
| 3 | Retry/fallback | upstream always 502 | **9.005 s**, 4 attempts, client gets 502 | WARY (by design: 3 s × 3) |
| 4 | Body parse | 10 230 KB body | p50 **169.54 ms** (third run 174.78) | WARY |
| 5 | Memory | 25 × 9 MB concurrent bodies | heap peak **3145.2 MB**, **119.8 MB/request** | WARY/BAD |
| 6 | Concurrent streams | 400 concurrent | TTFT p50 161.25 / p95 281.21 ms; 43-196 refused | WARY (TCP accept queue) |
| 7 | SSE copy | `SSECopy`, 2000 events of 100 B | 2.40 ms/op, 2 232 allocs, 1.03 MB/op | WARY (alloc-heavy) |
| 8 | Daily blob RMW | 1 MB read-modify-write | p50 2.62 / p95 5.25 ms | HEALTHY |
| 9 | Translation | Claude chunk → OpenAI | 3.43 µs, 51 allocs | HEALTHY |
| 10 | Middleware chain | full admission, instant upstream | p50 1.04 / p95 2.54 / p99 5.77 ms | HEALTHY |
| 11 | Token saver | `all_on`, 1 MB | p50 **493.30 ms** (third run) | BAD (caveman dominates) |
| 12 | Body parse | 1 MB body | p50 **20.55 ms** (third run) | HEALTHY, near the 25 ms line |
| 13 | Combo selection | 4 strategies, 100 KB | 1.00-1.03 ms each | HEALTHY |
| 14 | Auth cache | hit vs argon2 miss | p50 1.04 vs 1.00 ms | HEALTHY (no difference visible) |
| 15 | Peek overhead | TTFT over mock's 20 ms | **+0.95 ms** peek, +1.10 Claude lane, +0.77 Responses | HEALTHY |
| 16 | Usage insert | disk vs `:memory:`, 8 writers | disk **143 µs**, 5.5-5.8 k/s; memory **28-38 µs**, 79-81 k/s | HEALTHY |
| 17 | ITL | 200 tokens, whole vs split events | whole p50 5.21 / p95 5.60, jitter **0.40 ms**; split p50 5.52 / p95 8.01, jitter **2.49 ms** | HEALTHY |
| 18 | Transport pool | cold TLS; connections after use | 2.05 ms cold; 2 conns after 201 sequential; 48 after a 200 burst | HEALTHY (cap 128/host) |
| 19 | Boot | real binary until `/health` 200 | cold **688 ms**; warm **168-213 ms** | HEALTHY |
| 20 | Settings/models | `GetSettings`; `GET /v1/models` | 6 143 ns; p50 0.51 ms | HEALTHY |
| 21 | Rate limiter | acquire+release ops/s | **18 616 / 18 289 / 18 294** at c=1/8/64; wait p95 0 ms | HEALTHY |
| 22 | Heartbeat | one heartbeat write | p50 16 ns / p95 26 / p99 30 | HEALTHY |
| 23 | Frontend | entry JS served | 301 099 B raw → **72 922 B** brotli, 1.3 ms | HEALTHY (<200 KB br) |

Also measured outside the ranked set: metrics export 28.01 series per
provider/model pair (5 602 series, 481 780 B, 3.0 ms scrape); graceful shutdown
~5 s idle; structured log encode ~0.7 µs/line.

### Crosscheck agreement

| Item | Third run | First two runs | Agreement |
|---|---|---|---|
| `caveman` 1 MB p50 | 497.90 ms | 493.00 / 490.60 | within 1 % |
| `all_on` 1 MB p50 | 493.30 ms | 494.72 | within 0.3 % |
| Body parse 1 MB p50 | 20.55 ms | 20.45 / 21.22 | within 4 % |
| ITL whole p50 / p95, jitter | 5.21 / 5.60, 0.40 ms | 5.22 / 5.61, 0.40 | exact |
| ITL split p50 / p95, jitter | 5.52 / 8.01, 2.49 ms | 5.51 / 8.02, 2.51 | exact |
| Limiter ops/s (c=1/8/64) | 18 616 / 18 289 / 18 294 | 18 427 / 18 157 / 18 108 | within 2 % |

### What to do with it

- **P0: cap or prefilter `caveman`.** Its regex work over the whole body costs
  ~0.48 ms/KB (about 2 MB/s), so 1 MB ≈ 0.5 s and 10 MB ≈ 4.8 s. It is off by
  default; do not enable it by default until it is bounded.
- **P1: large bodies.** ~100-120 MB transient heap per 9 MB request and
  ~170 ms parse at 10 MB. Stream into the parser or lower the cap if 10 MB
  bodies are not a supported shape.
- **P1: bound the peek by time, not only bytes.** The fast path adds ≤1.5 ms,
  but a slow preamble can hold the client for seconds.
- **P2:** a hard-502 upstream costs 9 s before the error; usage inserts on disk
  are ~5× slower than in memory (still far above the "tens/s" bad line); there
  is a TTFT metric but no ITL metric.
- **Healthy, no action:** ITL, heartbeat, SSE scan, translation, admission,
  combo selection, limiter, transport reuse, settings/models, boot, frontend.

Limits: no mutex/block profile (B5 unmeasured), `-race` impossible on this
host, 400-concurrency ceiling from `ulimit -n`, single 5 ms upstream interval
for ITL, and the GHE/Responses/Kiro/Antigravity lanes were not all exercised.

## Gateway comparison (2026-12-16) - historical

Measured on 2026-12-16 with the same OpenAI-compatible load against a local mock
upstream (5 ms fixed latency, unique payloads, no cache hits). Each gateway ran
500 requests per concurrency level at c1, c10, c50 and c100, in both streaming
and non-streaming modes, after 100 warm-up requests. The table shows the median
of 3 runs, non-streaming mode.

| Metric | 9RouterX 1.8.4 | OmniRoute 3.8.55 | 9Router 0.6.3 |
|---|---|---|---|
| Install size on disk | 54 MB | 2033 MB | 63 MB |
| Startup | 993 ms | 4457 ms | 4675 ms |
| Idle RSS | 6.6 MB | 10.9 MB | 6.1 MB |
| p50 at c1 | 81.3 ms | 350.9 ms | 12.7 ms |
| Throughput at c10 | 23.4 req/s | 1 req/s | 190 req/s |
| p50 at c10 | 403.8 ms | 3501.8 ms | 50 ms |
| Throughput at c50 | 14.8 req/s | 0.9 req/s | 192.4 req/s |
| Failed at c50 (of 500) | 193 | 250 | 0 |
| Throughput at c100 | 11.3 req/s | 0.4 req/s | 188.4 req/s |
| p50 at c100 | 4417.4 ms | 11210.9 ms | 510.1 ms |
| Failed at c100 (of 500) | 284 | 440 | 0 |

Streaming results follow the same ordering. 9RouterX reached 20.9 req/s at c10
with no failures, then 15.5 req/s at c50 (223 failed) and 7.2 req/s at c100 (367
failed); 9Router reached 187.7, 197 and 141.8 req/s with no failures; OmniRoute
stayed near 1 req/s with 70, 222 and 362 failures at c10, c50 and c100 (and 8 at
c1).

These numbers are for 9RouterX 1.8.4, five minor versions before the current
release, and have not been re-run. Treat them as history, not as a claim about
the current build.

## Reproduce and raw data

In-process audit: the harness lives outside the repository and is not
committed; the method and every number are in the audit tables above.

Gateway comparison, from the repository root:
`REQUESTS=500 WARMUP=100 bash benchmark/run_gateway_comparison.sh`.
The median summary table (streaming and non-streaming, all metrics) is in
[SUMMARY.md](https://github.com/yanstd888/9routerx/blob/main/benchmark/results/2026-12-16/SUMMARY.md).
Per-run JSON and the environment record stay local; raw results are not
committed.

Hardware for both: AMD Ryzen 5 7600X (12 threads), 47.2 GB RAM, Windows 11,
Go 1.27.5, Node.js 26.8.1. The gateway comparison used 9RouterX 1.8.4
(latest on npm at run time), OmniRoute 3.8.55 and 9Router 0.6.3. Both are
mock-upstream measurements of gateway overhead, not live-provider tests;
absolute numbers will differ on other hardware and with other gateway
settings.
