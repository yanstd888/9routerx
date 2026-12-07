## Fixed
- Unknown Claude content blocks silently dropped (D8-FA-1). `TranslateClaudeResponseToOpenAI` mapped every non-text/thinking/tool_use block to nothing, losing `redacted_thinking` traces, `server_tool_use` calls, and `web_search_tool_result` payloads. Multi-turn conversations that depend on these blocks (especially agentic flows with server-side tools) break silently.
## Verification
- Red-first: `TestTranslateClaudeResponse_UnknownContentBlocksPreserved` — redacted_thinking data now appears in reasoning_content; unknown blocks carried as `claude_content_blocks` on the message object.
- Full translator test suite green.
