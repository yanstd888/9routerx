---
bump: patch
---
fix(proxy): align the Gemini relay lane with the shared converters

- The Gemini-native non-stream reply now goes through
  TranslateGeminiResponseToOpenAI (finishReason table and tool calls survive),
  classifies a 200 error envelope as a failure via InbandErrorFailure, and runs
  the shared EmptyUpstreamError gate unless the caller marked the answer final
  (WithEmptyCompletionAllowed).
- The Gemini stream accepts both bare payloads and raw `data:` lines, records
  TTFT on the request, and mirrors the translated output into ResponseBuf.
- Additional Gemini finish reasons (LANGUAGE, SPII, IMAGE_SAFETY,
  IMAGE_PROHIBITED_CONTENT, IMAGE_RECITATION) map to content_filter.
