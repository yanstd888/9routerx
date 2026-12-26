## Fixed

- The `martllm` provider's built-in model list no longer offers `anthropic/claude-sonnet-5.5`, `anthropic/claude-haiku-5.5` or `anthropic/claude-opus-5.5`, which MartLLM stopped serving (they answered model-not-found). The other eight built-in models and the live `/v1/models` fetch are unchanged.

## Verification

- Every remaining id is listed on `https://api.martllm.com/v1/models`; the `martllm` case in `internal/providers/aggregators_test.go` matches the new list.
