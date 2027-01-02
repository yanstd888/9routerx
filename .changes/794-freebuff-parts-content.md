### Fixed
- Freebuff: a leading system message whose content is a content-part array keeps every part; the Buffy marker is prepended as a text part instead of overwriting the prompt.

### Verification
- `go test ./internal/proxy/executor/ -count=1` (regression: `TestFreebuff_EnsureMarker_PreservesContentParts`, red on origin/main)
- `go vet ./internal/proxy/executor/`
- `gofmt -l internal/proxy/executor/` → clean
