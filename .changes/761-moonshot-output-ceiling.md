## Fixed
- Moonshot Kimi models advertised their whole context window as the output ceiling, so `/v1/models/info` reported `max_input_tokens: 0` and generated client configs reserved the entire window for completion. K3 models now use the documented 131072 default and K2 models 65536 (triage #245).

## Verification
- `go test ./internal/providers/` — `TestMoonshotPinnedCatalogAndBrand` asserts the per-model `MaxOutput` and fails against the previous `MaxOutput == ContextWindow` values.
