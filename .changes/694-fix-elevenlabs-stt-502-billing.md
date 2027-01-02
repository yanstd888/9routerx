### Fixed
- ElevenLabs STT no longer records a successful request (and bills its usage) when the upstream body cannot be rendered; the failure surfaces as a 502 instead.

### Verification
- `go test ./internal/handlers/media -count=1`
- `go vet ./internal/handlers/media/`
- `golangci-lint run --new-from-rev origin/main ./internal/handlers/media/...`
- New test `TestHandleSTT_ElevenLabs_InvalidUpstreamBodyIsNotBilled` asserts 502 and no recent-usage record.
