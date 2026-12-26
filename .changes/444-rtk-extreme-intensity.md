# perf(rtk): add extreme intensity to Headroom guard + text compression

RTK settings (`RTKMode`/`RTKIntensity`) were parsed into config but never
wired into the actual compression logic — everything was hardcoded at
`standard`. This PR threads `RTKIntensity` through the Headroom in-flight
compression guard and the text RTK compressor, and adds a new `extreme`
level.

- Headroom: `MinShrinkRatioForIntensity()` maps intensity to the
  phantom-savings shrink ratio (`minimal` 0.02 / `standard` 0.05 /
  `aggressive` 0.10 / `extreme` 0.20). In `extreme` mode any request
  carrying tool results is skipped entirely (text-only conversations only).
- Text RTK: `resolveLimits()` gains `extreme` — maxLines/maxChars ÷ 4
  (vs ÷ 2 for `aggressive`).
- Wiring: `TokenSaverConfig.RTKIntensity()` getter; `fallback.go` passes it
  into `headroom.Compress(...)`.

Default intensity remains `standard`, so behaviour is unchanged unless an
operator sets the persisted `rtkIntensity` setting to `"extreme"` (the
`RTK_INTENSITY` env var has no config binding — intensity is read from
`SettingsData.RTKIntensity` at startup).

## Verification
- `go build ./internal/... ./cmd/...`
- `go test ./internal/headroom/ ./internal/tokensaver/ ./internal/handlers/shared/` — all pass
