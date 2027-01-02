## Fixed
- RTK no longer rewrites a tool result it cannot identify: filters are chosen only by the originating command, never by content. Unresolved, compound (`df -h; du -sh`), read-like (`cat`, `sed`, `head`…), already-RTK-compressed, and valid-JSON bodies pass through byte-identical, so smart truncation can no longer corrupt a JSON document or delete a file the agent asked to read.
- git-status keeps untracked file names, git-log keeps `--oneline` subjects, and Go/pytest SKIP lines keep their reasons.
- Include/drop deletions and match-output summaries can no longer silently replace substance: deletions carry an omission marker with the dropped-line count, and a one-line summary only replaces a body that carries nothing beyond it.
- `read_file`/`view_file`/`search_files`/`write_file`/`edit_file` join the protected tools, WARN lines count as diagnostics during truncation, curl headers are kept, and compression never grows a body.

## Verification
- New `rtk_substance_test.go` pins each case above; full `internal/tokensaver` suite and the chat RTK fixture tests green.
- A/B shadow rerun on the same 47-payload corpus: named needles 33/33 in every variant (was: untracked/JSON/SKIP lost), empty-command probes 0% rewritten (was 90-99% deleted).
