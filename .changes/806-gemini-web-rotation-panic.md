### Fixed
- The detached Gemini Web rotation loop now recovers a panic and logs it instead of ending the gateway process, matching the file's fail-open contract (triage 296).

### Verification
- `TestGeminiWebRotationRecoverContainsAPanic` (does not build on origin/main, passes with the fix).
- `go test ./internal/proxy/executor/ -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
