## Added
- `meta-web` provider: Meta AI (meta.ai) via web session. Distinct from
  `muse` (Meta Model API) and `muse-web` (Baidu Yiyan/ERNIE). Chat gated
  behind `ENABLE_WEB_EXECUTORS` (default off).

## Changed
- `codebuddy-intl` identity unified to one constant (`2.175.0`). Chat,
  registry, billing, and OAuth surfaces now emit the same identity.
- Custom openai-compatible nodes with `apiType: "responses"` are probed
  with `POST /responses` instead of `GET /models`.
- README env var names corrected (5 entries were wrong spellings that
  silently did nothing).

## Fixed
- SSRF via proxy-test handler: `testURL` was not validated against the
  netguard predicate before dialing.
- Claude translator silently dropped unknown content block types
  (`redacted_thinking`, `server_tool_use`, `web_search_tool_result`).
- Updater rollback could brick an install: `.old` backup removed before
  the new binary was started.
- Updater download URL not scheme-validated (SSRF-by-manifest).
- MITM handler missing read deadline (slow-loris connection exhaustion).
- CSRF defense-in-depth for dashboard POST routes (Origin/Sec-Fetch-Site).
- `headroom` compressor response read unbounded (32 MiB cap added).
- Response compression buffer unbounded (32 MiB cap added).
- Rate limiter active counter map leak for concurrency-only keys.
- Duplicate `arcee-ai` executor registration removed.
- network-smoke workflow ran a nonexistent `network` build tag.
- npm wrapper publish not gated on platform-package success.
- Workflow jobs missing `timeout-minutes` (6h default burn).
- Missing `.changes/README.md` referenced by CI and AGENTS.md.
- Changelog fragment naming convention enforced.
- Docs-only exemption in fragment gate narrowed (README.md changes now
  require a fragment).
