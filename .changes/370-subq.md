## Added

- SubQ provider: OpenAI-compatible API-key lane for SubQ Savant
  (`subq-savant-1.4`, alias `subq-savant-latest`) at
  `https://api.subq.ai/v1/chat/completions`, with a 4M-token context,
  always-on reasoning (`reasoning_effort` low/high/max), vision/file input,
  tools. The vendor documents every Savant rate as free, so no pricing
  entry is recorded. Temperature is fixed at 1 upstream, so other values are
  dropped before forwarding and generic effort levels are mapped onto
  low/high/max. The Snap decision model is not a chat model and is filtered
  out of the live catalogue.

## Verification

- `go test ./internal/providers/ -run 'TestSubq|TestFilterSubq' -count=1`
- `go test ./internal/proxy/executor/ -run 'TestNormalizeSubq|TestForwardSubQ' -count=1`
