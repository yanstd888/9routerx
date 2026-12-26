## Fixed

- `zcode` connections answer again: the executor now mirrors the ZCode 4.2.1 client identity on the plan lane — the plain `4.2.1` version in `x-zcode-app-version` and the user agent, the rebuilt system prefix, and `macos` as the os category for darwin. Since the client rotation of 2026-12-14 the plan gateway refused the previous `4.0.0.10870` + 3.16.3 identity with `405 / 3012 "Unsupported client. Please use the official ZCode client."` (#496).
- Added `ZCODE_IDENTITY_CLI_PREFIX` and `ZCODE_IDENTITY_STABLE_PREFIX` so the next client rotation can be probed without a rebuild.

## Verification

- `TestZcodeAppVersionMatchesThePinnedClientBuild` and `TestZcodeSystemBlocksCarryAssetPrefixes`; `go vet ./...` and `go test -count=1 ./...` pass (the dashboard-embed packages once `web/dist` is built).
- Live matrix on 2026-12-26 against `https://zcode.z.ai/api/v1/zcode-plan/anthropic/v1/messages`, one plan token, 17 requests in one minute: only the 4.2.1 asset with `4.2.1` and `ZCode/4.2.1` is served (content 3/3, event stream 2/2); every other pairing of old/new asset and version answered `3012` or the empty success envelope.
- End to end on a linux/arm64 gateway: `zcode/glm-5.4` went from `405 3012` to `200` on `/v1/messages` and on `/v1/chat/completions`, plain and streamed.
