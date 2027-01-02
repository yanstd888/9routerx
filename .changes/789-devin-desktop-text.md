### Fixed
- Devin desktop request conversion now extracts text from every content block (`text`, `input_text`, `output_text`, tool results) and from object-shaped content instead of silently sending an empty prompt.

### Verification
- `go test ./internal/proxy/executor/ -count=1` (new `TestDevinDesktopTextContentShapes`)
- `go vet ./internal/proxy/executor/`
- `gofmt -l internal/proxy/executor/`
- `golangci-lint run --new-from-rev origin/main ./internal/proxy/executor/...`
