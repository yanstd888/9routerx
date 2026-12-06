## Added
- `meta-web` provider: Meta AI (meta.ai) via web session. Distinct from
  `muse` (Meta Model API) and `muse-web` (Baidu Yiyan/ERNIE). Alias `maweb`;
  models `muse-spark`, `muse-spark-thinking`, `muse-spark-contemplating`.
  Chat gated behind `ENABLE_WEB_EXECUTORS` (default off) + per-provider
  dashboard toggle. Wire protocol ported from OmniRoute `muse-spark-web`
  (v3.8.55 @ cc595e50, MIT).
## Changed
- `codebuddy-intl` identity unified to one constant: `providers.CodebuddyIntlVersion`
  (`2.175.0`). Chat, registry, billing, and OAuth surfaces now emit the same
  `CLI/2.175.0 CodeBuddy/2.175.0` UA. Added `X-IDE-Version` to registry and
  billing (was missing). Added intl-only `X-Agent-Type: main` and
  `X-Agent-Runtime: other` to the chat lane (CN lane untouched).
## Fixed
- Custom openai-compatible nodes with `apiType: "responses"` were probed with
  `GET /models` — but a Responses-only gateway treats `/models` as optional.
  The probe now POSTs to `/responses` for those nodes and applies the same
  verdict rule as the Anthropic branch (only 401/403 are key faults).
## Verification
- Red-first tests for all three areas: `codebuddy_intl_identity_test.go` (mutation
  proof: flip one surface → test red), `connection_probe_responses_test.go` (URL +
  method + 401/404 verdict split), `meta_web_test.go` (cookie normalization, WS
  token extraction, Heisenberg refresh best-effort, cache dedup).
- `go build ./...`, `go vet ./internal/...`, full `go test ./internal/... -count=1`
  green; web `bun test src scripts` 952 pass; svelte-check ratchet 63 errors
  (baseline); oxlint clean.
