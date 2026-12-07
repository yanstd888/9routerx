## Fixed
- Unbounded response buffering in `compressingResponseWriter` (D4-FA-2).
  Every byte of a non-streaming response was held in `c.buf` with no ceiling —
  a handler emitting a very large JSON result was held entirely in memory
  before gzipping.
## Verification
- Added `maxCompressedResponseBytes = 32 << 20` cap. Past the cap, switches
  to passthrough — the client loses compression but keeps the response.
- Full middleware test suite green.
