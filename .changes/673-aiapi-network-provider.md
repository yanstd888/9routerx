## Added

- AI API (`aiapi-network`) joins the API-key providers: an OpenAI-compatible endpoint at `https://api.aiapi.network/v1/chat/completions` with a Bearer key, routed through the shared OpenAI executor. It ships with three built-in chat models (`deepseek-v4.1-flash`, `glm-5.3-flash`, `gpt-6.1-terra`); **Check Latest Models** reads the keyed `https://api.aiapi.network/v1/models`. Existing connections, defaults and combos are unchanged.

## Verification

- `aiapi-network` case in `internal/providers/aggregators_test.go`, and `wires the aiapi-network provider end-to-end` in `web/src/lib/providers.test.ts`.
