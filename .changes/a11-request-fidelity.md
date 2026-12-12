---
bump: patch
---
fix(translator): carry Claude top_p and stop_sequences and validate max_tokens

- The Claude→OpenAI conversion forwards top_p and stop_sequences
  (normalized to OpenAI's stop: a non-empty string or the non-empty members
  of the array).
- max_tokens is forwarded only when it is a positive whole number within
  int32; an invalid value is omitted so the upstream applies its own default
  instead of rejecting the request.
