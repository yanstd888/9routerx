## Fixed

- `internal/proxy/executor/gemini_web_image.go`: the Gemini Web multipart upload no longer interpolates client-controlled values into part headers. The media type is validated with `mime.ParseMediaType` (falling back to `image/png`) and the file name maps backslash to underscore as well as quote, CR and LF, so a CRLF in a data URL header cannot inject extra part headers and a trailing backslash cannot escape the closing filename quote.

## Verification

- `TestGeminiWebMultipartBodySanitizesHeaders` (`internal/proxy/executor/gemini_web_image_test.go`): a body built with MIME `image/png\r\nX-Injected: 1` and name `a\` carries no injected header line, keeps `filename="a_"`, and emits `Content-Type: image/png`; it fails on origin/main and passes with the fix.
- `gofmt -l`, `go test ./internal/proxy/executor -count=1`, and `go vet ./internal/proxy/executor/` all clean.
