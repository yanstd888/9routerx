## Fixed

- `internal/handlers/chat/{codex_fast.go,claude_cloaking.go,tool_repair.go,legacy_media.go,capacity_adapter_history.go,forward.go}`: the decode→mutate→re-marshal lanes now decode with `json.UnmarshalNumbered` from `internal/fastjson` (UseNumber), so integers above 2^53 (snowflake IDs, token counts) survive the round trip instead of silently becoming `float64`.
- `internal/handlers/chat/forward.go`: the strict tool-schema lookup was extracted into `normalizeStrictToolSchemas`; it still returns the decoded model name for the later error-attribution path, and now preserves large integers in the rewritten body.

## Verification

- New regression tests in `internal/handlers/chat/phase2_json_numbers_test.go` send `9007199254740993` through each of the seven sites and assert the value is unchanged; bodies with no transform are asserted byte-for-byte unchanged.
- Before the fix, all seven tests fail with `9007199254740992` (or `9.007199254740992e+15`), proving the corruption.
- After the fix: `HOME=/tmp/9rx-testhome ROUTERX_BLOCK_NET=1 go test -count=1 ./internal/handlers/chat -run '^TestPhase2' -v` passes.
- `go vet ./...` exits 0.
- `ROUTERX_BLOCK_NET=1 go test ./... -count=1` exits 0.
- `govulncheck ./...` reports no vulnerabilities.
- `GOOS=linux gosec -fmt json ./...` plus `scripts/gosec-ratchet.sh`: `gosec issues: 652 (baseline 652)`.
- `bun test src scripts --dots` exits 0.
- `bun run ratchet:svelte` exits 0: 0 unresolved identifiers, 0 errors (baseline 0), 39 warnings (baseline 39).
