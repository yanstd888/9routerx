## Fixed
- Unbounded read of the compressor response in headroom/client.go (D4-FA-1).
  `io.ReadAll(resp.Body)` with no size cap — a compromised or misbehaving
  compressor can stream an arbitrarily large JSON document; without a cap
  the buffer exhausts process memory.
## Verification
- Added `io.LimitReader(resp.Body, 32<<20)` — 32 MiB ceiling, generous for
  a compression response (the request itself is capped at 40 MiB by MaxBody
  middleware).
- Full headroom test suite green.
