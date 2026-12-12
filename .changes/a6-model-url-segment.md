---
bump: patch
---
fix(proxy): escape the model id as one URL path segment

Gemini-native and OpenCode-Go Gemini URLs interpolated the resolved model id
raw: a "/" added a path segment, "?" started a query and "#" dropped the rest,
so the upstream could address a different resource than the gateway routed.
ModelURLSegment path-escapes the id and refuses empty, "." and "..", which
survive escaping and would be moved by path normalization; callers report a
request-scoped 422.
