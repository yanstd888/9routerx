# 9Router benchmark results

> Every table below is a dated snapshot. **Historical** measurements are kept
> for context and are not comparable with each other. **Current release facts**
> are the only numbers safe to quote today.

## Current release facts (v1.14.0, 2026-12-29)

| Metric | 9RouterX | How measured |
|---|---|---|
| Binary size (linux-amd64) | **58.3 MB** (58,339,488 bytes; 55.6 MiB) | `gh release view v1.14.0 --json assets`, asset `9routerx-linux-amd64` |
| Runtime dependencies | None (single Go binary) | Native Go build, `CGO_ENABLED=0` |

The release artifact is the source of truth for installation footprint. Older
Go proxy builds were smaller, and quotes of those sizes are historical.

## In-process performance audit (2027-01-01)

Measured on `main` at `941a92a7` (VERSION 1.14.0) with an external, uncommitted
integration/perf harness, repeated, and key items crosschecked a third time.
Verdict: **HEALTHY on the request/stream path, WARY overall**. Two measured
items are BAD: the `caveman` token saver (p50 493.00 ms at 1 MB; third run
497.90 ms, within 1 %) and stream peek on a pathological 100 ms-drip upstream
(5114.79 ms held before the first client byte; the fast path adds +0.95 ms).
Large bodies are the next watch item: 1 MB parse p50 20.55 ms, 10 230 KB parse
p50 169.54 ms, and ~100-120 MB transient heap per 9 MB concurrent request.

| Item | Measured |
|---|---|
| Rate limiter acquire+release | 18 616 / 18 289 / 18 294 ops/s at c=1/8/64 |
| ITL, whole / split SSE events | p50 5.21 / 5.52 ms, jitter 0.40 / 2.49 ms |
| Peek overhead over 20 ms upstream | +0.95 ms (fast path); 5.1 s hold on a 100 ms-drip preamble |
| Usage insert, disk vs memory | 143 µs / 5.5-5.8 k ops/s vs 28-38 µs / 79-81 k ops/s |
| Boot until `/health` 200 | 688 ms cold, 168-213 ms warm |
| Frontend entry JS | 301 099 B raw → 72 922 B brotli |

Full ranked table, crosscheck agreement and the fix list:
[`wiki/benchmark.md`](../wiki/benchmark.md). Limits: no `-race` (no CGO/gcc on
the audit host), 400-concurrency ceiling from `ulimit -n` 3200, and only the
paths listed there were exercised. No provider or account was contacted.

## Gateway comparison (2026-12-16)

Same host, same mock upstream (5 ms latency), same OpenAI-compatible load:
500 requests per level, c1/10/50/100, both streaming and non-streaming, 100
warm-up requests, median of 3 runs. Versions: 9RouterX 1.8.4 (latest npm release
at run time; this repo was v1.9.0), OmniRoute 3.8.55, 9Router 0.6.3.

| Metric (non-streaming) | 9RouterX | OmniRoute | 9Router |
|---|---|---|---|
| Install size on disk | 54 MB | 2033 MB | 63 MB |
| Startup | 993 ms | 4457 ms | 4675 ms |
| Idle RSS | 6.6 MB | 10.9 MB | 6.1 MB |
| p50 at c1 | 81.3 ms | 350.9 ms | 12.7 ms |
| Throughput at c10 | 23.4 req/s | 1 req/s | 190 req/s |
| Throughput at c100 | 11.3 req/s | 0.4 req/s | 188.4 req/s |
| p50 at c100 | 4417.4 ms | 11210.9 ms | 510.1 ms |
| Failed at c100 (of 500) | 284 | 440 | 0 |

9RouterX had the fastest startup and the smallest install, but lower sustained
throughput than 9Router and 193/284 failures at c50/c100 in this default setup.
Full per-level table: `benchmark/results/2026-12-16/SUMMARY.md`. Hardware: AMD
Ryzen 5 7600X, 47.2 GB RAM, Windows 11, Go 1.27.5, Node.js 26.8.1. This measures
gateway overhead against a mock upstream, not a live provider.

## Historical benchmark: Go proxy vs legacy Next.js (2026-12-08)

- **9RouterX version:** v1.8.0 (tagged 2026-12-07; commit range not recorded)
- **Hardware:** not recorded in the original run
- **Load generator:** [`hey`](https://github.com/rakyll/hey)
- **Upstream:** mock OpenAI-compatible server, 5 ms simulated latency
- **DB:** SQLite in WAL mode, shared between the Go proxy and Next.js
- **Status:** historical. The legacy Next.js target is no longer the shipped
  product, and these numbers were taken before the gateway benchmark harness.
  Superseded by the 2026-12-16 gateway comparison above; kept for context only.

### Headline results

| Metric | Go proxy | Legacy Next.js | Speedup |
|---|---|---|---|
| Peak RPS (non-stream) | 5,920 | 505 | 11.7x |
| Peak RPS (stream) | 5,437 | 429 | 12.6x |
| Avg latency c=100 | 11 ms | 108 ms | 9.8x |
| Memory (RSS) | 42.5 MB | 270.9 MB | 6.4x lighter |
| Startup time | <100 ms | ~3–5 s | 30–50x |

### Non-streaming (`POST /v1/chat/completions`, `stream: false`)

| c | Go RPS | Go avg | JS RPS | JS avg | Speedup |
|---|---|---|---|---|---|
| 1 | 150 | 6.7 ms | 104 | 9.6 ms | 1.4x |
| 5 | 811 | 6.1 ms | 405 | 12.2 ms | 2.0x |
| 10 | 1,590 | 6.1 ms | 413 | 23.3 ms | 3.8x |
| 25 | 3,192 | 6.6 ms | 461 | 43.2 ms | 6.9x |
| 50 | 3,541 | 9.9 ms | 499 | 61.2 ms | 7.0x |
| 100 | 5,920 | 11.2 ms | 505 | 107.8 ms | 11.7x |

### Streaming (`POST /v1/chat/completions`, `stream: true`)

| c | Go RPS | Go avg | JS RPS | JS avg | Speedup |
|---|---|---|---|---|---|
| 1 | 145 | 6.9 ms | 105 | 9.5 ms | 1.3x |
| 5 | 748 | 6.7 ms | 417 | 11.8 ms | 1.7x |
| 10 | 1,492 | 6.7 ms | 438 | 22.0 ms | 3.4x |
| 25 | 3,500 | 6.5 ms | 467 | 42.2 ms | 7.4x |
| 50 | 3,521 | 9.8 ms | 424 | 71.3 ms | 8.3x |
| 100 | 5,437 | 14.2 ms | 429 | 133.3 ms | 12.6x |

### Memory usage

| Component | RSS |
|---|---|
| Go proxy | 42.5 MB |
| Next.js (Node.js) | 270.9 MB |
| Ratio | 6.4x (Next.js uses 6.4x more RAM) |

### Key observations

1. The Go proxy scaled with concurrency until the mock upstream saturated.
2. Next.js capped at ~500 RPS regardless of concurrency, consistent with a
   single-threaded Node.js event loop bottleneck.
3. Go latency stayed flat (6–14 ms) while Next.js climbed from 10 ms to 133 ms.
4. Go used 42.5 MB RSS against 270.9 MB for Next.js.
5. Go started in under 100 ms; Next.js took 3–5 seconds.

### Notes

- Mock upstream had 5 ms simulated latency.
- Both servers used the same SQLite DB (WAL mode) for auth and model resolution.
- The Go proxy read from SQLite per request, same as Next.js.
- At the time: 82 unit tests passing across 7 packages.

## Historical runner sample output (date, version and hardware not recorded)

This table was produced by `benchmark/runner.go`, not by `hey`. It is a
different load generator with a different request budget and success
criteria, so its peak RPS is **not** comparable with the 5,920 RPS above.
Regenerate it on the current release before quoting any number.

| Concurrency | Total reqs | RPS | Avg latency | p50 | p95 | p99 | Max latency |
|---|---|---|---|---|---|---|---|
| 1 | 500 | 382.7 | 2.60 ms | 2.53 ms | 2.67 ms | 5.10 ms | 16.51 ms |
| 10 | 500 | 3,786.9 | 2.59 ms | 2.37 ms | 3.48 ms | 8.24 ms | 8.70 ms |
| 25 | 500 | 7,691.9 | 3.01 ms | 2.28 ms | 11.65 ms | 15.60 ms | 20.96 ms |
| 50 | 500 | 11,852.6 | 3.76 ms | 2.63 ms | 11.71 ms | 15.05 ms | 18.45 ms |
| 100 | 500 | 13,216.1 | 6.08 ms | 4.27 ms | 16.53 ms | 19.98 ms | 20.74 ms |

## How to reproduce

### Option A: native Go runner (recommended, zero dependencies)

Start 9RouterX first, then point the runner at it:

```bash
go run ./benchmark \
  -target http://127.0.0.1:20128/v1/chat/completions \
  -key "$BENCH_KEY" \
  -requests 500 \
  -concurrency 1,10,25,50,100
```

`-json <path>` writes machine-readable results, `-unique` makes every request
payload unique, and `-warmup N` discards N warmup requests.

### Option B: bash comparison script (`hey`)

```bash
# Run comparison benchmark (mock upstream, temporary DB, both servers)
bash benchmark/run_comparison.sh

# Or manually:
go run ./benchmark mock &                       # mock upstream on :20199
go build -o /tmp/9routerx ./proxy/cmd/9routerx/   # build 9RouterX
DATA_DIR=<db_dir> PORT=20131 /tmp/9routerx &       # start 9RouterX

# Benchmark 9RouterX
hey -n 200 -c 10 -m POST \
  -H "Authorization: Bearer ***" \
  -H "Content-Type: application/json" \
  -d '{"model":"mock/mock-model","messages":[{"role":"user","content":"Hello"}],"stream":false,"max_tokens":10}' \
  http://127.0.0.1:20131/v1/chat/completions
```

The legacy Next.js side of `run_comparison.sh` needs a separate historical
Next.js checkout; it is not part of this repository anymore.
