---
bump: patch
---
fix(tokensaver): never hand back a nil body from a failed marshal

System-prompt injection discarded the json.Marshal error and returned
(out, true): a marshal failure could give the caller a nil or partial body
marked as changed. Every injection now goes through marshalBody and reports
"unchanged" (or the original body) when it fails. The shell-find filter also
recognizes Windows path output (drive letters and backslash separators), so
find output from a Windows shell is compressed like its unix form.
