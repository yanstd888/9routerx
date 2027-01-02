### Fixed

- Conol web requests no longer report a body read error as `conol upstream HTTP 200`: `conolDo` checks the HTTP status first and wraps a read failure as `conol read body: <err>`, so the two independent failures stay distinguishable.

### Verification

- `go test ./internal/proxy/executor/ -count=1` (regression: `TestConolDoDistinguishesBodyReadErrorFromStatus`)
- `go vet ./internal/proxy/executor/`, `gofmt -l` clean
