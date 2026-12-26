## Fixed

- HTTP request bodies are now bounded and oversized bodies answer `413` instead of a generic `400`: the dashboard mutation endpoints, SSO test endpoints, console log level, media deploy and music handlers cap reads with `middleware.CapBody` and map read errors with `middleware.WriteBodyReadError`.
- Media handler correctness: the direct TTS retry replays its buffered request body, the Codex STT timeout no longer cancels before the response body is read, the Codex image stream surfaces scanner errors and accepts data lines up to the 8MB frame ceiling, a failed ElevenLabs STT attempt is reported as a failure instead of an empty `200`, and image edits no longer send empty optional fields that override upstream defaults.

## Verification

- `internal/handlers/dashboard/body_limit_test.go`, `internal/handlers/media/body_handling_test.go`, `internal/middleware/max_body_test.go`, `internal/handlers/media/image_edits_test.go`, `internal/handlers/consolelog_level_test.go`, `internal/handlers/sso/sso_test.go` — offline regression tables (temp `HOME`, `ROUTERX_BLOCK_NET=1`), each failing on `origin/main` and passing here.
- Full `go test ./...`, `go vet ./...`, `golangci-lint --new-from-rev=origin/main` (0 issues) and the gosec ratchet (652 = baseline) all pass.
