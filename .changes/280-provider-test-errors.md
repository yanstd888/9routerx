### Fixed provider test messages and Nous Research model discovery

- Model tests, connection checks and notifications display the provider's message when a failure arrives as a nested object. A rejected provider catalog request keeps the dashboard session active.
- Nous Research checks use a free one-token inference request and refresh rejected or expired OAuth credentials. Catalog reads use the inference models endpoint and preserve both routed and local model IDs so sync can restore available models without adding a second provider prefix.
- Dashboard probes and catalog requests use the same default User-Agent as chat while preserving provider overrides. Offline Go and Bun tests cover rejection, refresh, model discovery, sync and error display. Based on decolua/9router commit `165f9b90` and the local 9router-go and xrouter references.
