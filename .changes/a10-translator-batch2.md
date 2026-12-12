---
bump: patch
---
fix(translator): strip Responses-only schema keywords and normalize agent args

- NormalizeToolSchemasForProvider now strips uniqueItems from Responses-shaped
  tools[].parameters (Codex rejects it outright) and removes the Agent tool's
  isolation property for non-Anthropic targets, on both the chat-shaped
  function schema and the Anthropic-shaped input_schema.
- Agent/subagent tool arguments are normalized before dispatch: prompt aliases
  (task, instruction, content, message) and description aliases (title,
  summary, task_description, name, desc) fold into the canonical keys, a
  missing description is derived from the prompt, and echoed thought or
  explanation fields are dropped.
