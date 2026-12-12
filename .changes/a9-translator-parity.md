---
bump: patch
---
fix(translator): close streamed tool input, map finish_reason to Responses incomplete, lock usage estimates

- content_block_stop closes a tool_use that streamed no input_json_delta
  with arguments "{}" (once), instead of leaving "", which OpenAI clients
  cannot JSON-parse.
- The Responses terminal maps finish_reason "length" to max_output_tokens
  and "content_filter" to content_filter as response.incomplete; an
  already-set reason (a truncated tool call) is never overwritten.
- promptEstimateFor takes statesMu, matching SeedStreamPromptEstimate.
- Remote image URLs for Gemini fileData derive a concrete MIME type from
  the extension instead of image/*, which Antigravity rejects with 400.
- Claude message blocks use a denylist: only provably empty blocks are
  dropped, so unknown, container and inline-tool blocks survive.
