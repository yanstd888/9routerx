### Fixed
- Reasoning tokens are no longer double-counted: every usage producer (Responses, Chat Completions, OpenCode Server) now reports completion tokens excluding the nested reasoning count, since pricing charges reasoning separately and aggregate totals add it back once.
- The usage ledger and daily aggregate completion columns carry completion plus reasoning, so quota and budget readers summing prompt+completion columns count the whole turn.

### Verification
- Red-green tests for Chat-shaped reasoning usage (total 200, not 240), the Responses completion fallback, and ledger columns summing to the stored total; translator and handlers/chat package tests pass.
