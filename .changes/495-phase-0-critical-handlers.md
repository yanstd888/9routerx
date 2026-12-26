## Fixed

- `internal/handlers/chat/multimodal.go`: STT `/v1/audio/transcriptions` no longer consumes the request body while reading `model`. The multipart body is buffered, `model` is rewritten in-place, and the rest of the multipart payload (including the uploaded audio) is forwarded intact.
- `internal/handlers/media/hermes_yaml.go`: model/delegation/auxiliary/role/env upserts now use literal replacement, so placeholders such as `api_key: ${{OPENAI_API_KEY}}` are no longer expanded to an empty value.
- `internal/handlers/media/tts_forward.go`: terminal NVIDIA TTS failures now always write their status and error body for normal clients, instead of returning silently after `done=true`.

## Verification

- `HOME=/tmp/9rx-testhome ROUTERX_BLOCK_NET=1 go test -count=1 ./internal/handlers/media ./internal/handlers/chat` exits 0.
- New regression tests failed before the fixes and pass after:
  - `TestHandleAudioTranscriptions_ForwardsMultipartBodyWithRewrittenModel`
  - `TestHermesYamlDollarValuesAreLiteral`
  - `TestForwardNvidiaTTS_TerminalFailureWritesError`
- `go vet ./...` exits 0.
- `ROUTERX_BLOCK_NET=1 go test ./... -count=1` exits 0.
- `govulncheck ./...` reports no vulnerabilities.
- `GOOS=linux gosec -fmt json ./...` plus `scripts/gosec-ratchet.sh`: `gosec issues: 652 (baseline 652)`.
- `bun test src scripts --dots` exits 0: 1034 pass, 0 fail.
- `bun run ratchet:svelte` exits 0: 0 unresolved identifiers, 0 errors (baseline 0), 39 warnings (baseline 39).
