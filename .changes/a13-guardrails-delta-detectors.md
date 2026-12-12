---
bump: patch
---
fix(guardrails): judge Anthropic stream deltas and resolve single detector names

- Anthropic SSE deltas carry text in an object (text, thinking, partial_json);
  the frame scanner read only a bare string delta, so streamed text was never
  scanned, masked or blocked. Both the read and the rewrite now walk the
  object's member keys.
- A policy that names one detector (email, jailbreak_dan, ...) now resolves to
  the group that detector belongs to instead of matching nothing and silently
  running no detector at all. Names are deduplicated; unknown names pass
  through.
