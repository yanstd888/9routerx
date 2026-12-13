### Added
- Complete `musat-web` (muse.ai) port from decolua/9router (MIT, pin 1742745): the browser turn loop (CDP through chromedp, the upstream timings, cookie jar seeded from the rotated session, media attachment wait and download, one browser context per account with an idle sweep, session-pool slots and a per-connection rate limit), the DOM scripts and prompt helpers as their own ported files, the `muse-chat`, `muse-image` and `muse-video` models with the image and video media lanes, and streaming chat answers. `muse-chat` stays visible in 9RouterX (a deliberate deviation: 9RouterX has always advertised this provider as `llm`).
- `hatch_sess` is now the only required cookie; `hatch_gw`, `hatch_vml` and `hatch_native_auth_device` are optional, matching the upstream session module.

### Verification
- Offline red-first tests: prompt parity, DOM selector presence, the turn loop through a fake browser runner, media delegation and error mapping, the global web-executor gate and the `MUSE_WEB_ENABLED` kill switch (mutation-checked). Full `go test ./...` green; `golangci-lint` ratchet clean.
- Both gates keep their default OFF. Live muse.ai runs (real cookies, a host with Chrome/Chromium) are owner-gated.
