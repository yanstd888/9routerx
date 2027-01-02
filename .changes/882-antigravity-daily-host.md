### Fixed

- `antigravity` and `gemini-cli` chat target
  `daily-cloudcode-pa.googleapis.com` again, the host already used by their
  media and usage RPCs. Moving chat to `cloudcode-pa.googleapis.com` in
  v1.11.0 made entitled accounts answer 429 RESOURCE_EXHAUSTED while quota
  remained (issue #519). A regression test pins both chat BaseURLs; usage,
  discovery and media hosts are unchanged.

### Verification

- `go test -count=1 -run TestAntigravityChatHostIsDaily ./internal/providers/`
- `go test -count=1 ./internal/providers/`
