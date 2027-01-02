### Fixed

- CLOVA Studio streaming: every tool call now emits its own header with its own index, and `partialJson` fragments append to the call they belong to. A single latch previously emitted one header and merged all later calls into the first.

### Verification

- `go test ./internal/proxy/executor -count=1`
- `go vet ./internal/proxy/executor/`
- `TestClovaConvertParallelToolCalls` covers two interleaved tool-call streams.
