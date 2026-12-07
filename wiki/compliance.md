---
title: Provider Compliance & Risk
order: 8
section: Using the Gateway
---
# Provider Compliance & Risk
9RouterX can reach a provider through different lanes: an official API, a
published free tier, or a browser session that was never designed for program
use. This page states plainly which lane is which, so you can choose the one
you are comfortable defending. Nothing here is advice on evading a provider's
controls, and nothing on this page is a guarantee of availability.
## The three lanes
| Lane | How it reaches the provider | Default state | You are responsible for |
|---|---|---|---|
| **Official API (API key or OAuth)** | The provider's own documented endpoint, authenticated with your key or an OAuth login. | Available as soon as the provider is configured. | Keeping your key private and staying within the provider's terms. |
| **Published free tier** | The provider's free quota, reached through its normal API. Limits and reset windows are listed in [Free Tiers](/9routerx/free-tiers). | Available as soon as a free-tier connection is configured. | Not treating the free tier as a guaranteed capacity; vendors rotate and cap it. |
| **Web-session / browser lane** | A logged-in browser session (cookie) or a local browser driver, used against a website rather than a public API. | **Off by default.** Turned on per provider with `ENABLE_WEB_EXECUTORS` plus an explicit dashboard toggle. | Your own compliance with that site's terms, and the fragility of a session that can change without notice. |
## Why the browser lane is off by default
The browser lane (`internal/webexec`, the TLS-stealth and CDP drivers) drives a
website the way a person would. That is inherently more brittle and more
ambiguous than an official API: session cookies expire, markup changes, and the
site's terms may not anticipate automated use at all. For those reasons the
gateway ships it disabled. Enabling it is an explicit, two-step choice, and the
default is off (`ENABLE_WEB_EXECUTORS=false` in `internal/config/config.go`,
with a per-provider switch in the dashboard).
Nothing in this project is designed to defeat a provider's anti-abuse systems,
and no claim of "unlimited" or "never hit a limit" applies to any lane. Free
tiers are subject to the caps in [Free Tiers](/9routerx/free-tiers) and to the
provider's own rules.
## Choosing a lane
1. **Prefer the official API.** It is the most stable and the clearest legally.
2. **Use the published free tier** when a free lane is all you need, and read
   its reset window first.
3. **Only then consider the browser lane**, if you have decided for yourself
   that the site's terms allow it and you accept that it can break.
## Related
- [Security](/9routerx/security) — credentials, keys, budgets.
- [Free Tiers](/9routerx/free-tiers) — per-provider quotas and sources.
- [Providers](/9routerx/providers) — which providers offer which authentication.
