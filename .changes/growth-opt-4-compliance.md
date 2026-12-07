## Added
- Wiki page `wiki/compliance.md` ("Provider Compliance & Risk"): a neutral
  three-lane table (official API / published free tier / browser-session),
  why the browser lane ships off by default (`ENABLE_WEB_EXECUTORS=false`,
  per-provider toggle), and how to choose a lane. No anti-ban or evasion
  framing.
- README "Secure by Default" links to it.
## Verification
- `go run ./tools/sitegen -out /tmp/_site_g4` exit 0; `compliance.html`
  rendered. Link targets (security, providers, free-tiers) all exist.
- Browser-lane default facts taken from `internal/config/config.go:72`
  (`ENABLE_WEB_EXECUTORS=false`) and the per-provider dashboard toggle.
