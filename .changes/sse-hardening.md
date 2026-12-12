---
bump: patch
---
fix(proxy): harden SSE relay framing, terminal injection and error classification

Ported from the 9router-go reference where it had drifted ahead of 9RouterX:
- HeartbeatWriter is frame-aware: a keep-alive is only emitted on a blank
  line boundary (LF or CRLF, with a pending CR never split), so a heartbeat
  can no longer land inside an SSE frame. The /v1/responses lane now gets a
  response.in_progress keep-alive that reuses the real response identity
  instead of a comment line it cannot parse.
- Exactly one [DONE] reaches the client: the sentinel is always the
  canonical frame, finish() skips the tail once it was written, and a
  preceding blank line is ensured so a terminal chunk and [DONE] sent
  back-to-back cannot merge into one payload.
- An injected terminal reports finish_reason "tool_calls" when a non-empty
  tool_calls delta was relayed, and empty-string finish_reason/stop_reason no
  longer count as terminal.
- The content peeker now holds split frames until they parse, holds
  banner-shaped assistant text (an upstream fault delivered as HTTP 200
  text) so the turn retries instead of showing the client an error message
  as the answer, and reports provider in-band error frames through
  ErrStreamingInbandError so the combo chain stops instead of failing over.
- Pre-output billing-quota frames (insufficient_quota,
  credit_balance_exhausted) are swallowed and reported as
  ErrStreamingPreOutputQuota: the stream was never committed, so the combo
  rotates accounts; the same frame after output is final
  (ErrStreamingInbandError) and is never retried.
- 200-body error envelopes keep their own 4xx/5xx status (only `status`,
  never `code`), and Responses-API failures nested under response.error are
  recognized. A 200 with a success envelope (`code:0`) and no completion is
  no longer mistaken for an answer.
- The SSE scanner recycles its 64KB buffer and hands a single data line
  through without a join; the Gemini lane has a bare Google RPC terminal
  envelope (SSEFormatGemini) and the copier takes a per-lane format.
