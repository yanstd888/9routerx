---
bump: patch
---

### Cap the gptme top-level `role` at 2000 characters

- GPT.me rejected long system and developer prompts with HTTP 400 `too_long`.
  Following the official client, 9RouterX now joins the instructions and keeps
  the first 2000 characters. The conversation history stays intact.
- Offline payload tests cover the limit, empty prompts, joined instructions,
  multibyte text and unchanged messages.
