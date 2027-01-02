### Fixed
- Gemini Web copied the account's session cookies to the server-named `x-goog-upload-url` after only an SSRF check, so a malicious or compromised upstream could receive them on its own host, in cleartext over http. The copy now requires https and a `google.com`/`googleapis.com` host, on top of the SSRF check (triage 292).

### Verification
- `go test ./internal/proxy/executor/ -count=1`
- `go vet ./internal/proxy/executor/`
- `gofmt -l internal/proxy/executor/`
- `golangci-lint run --new-from-rev origin/main ./internal/proxy/executor/...` (0 issues)
