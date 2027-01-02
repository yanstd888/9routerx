## Fixed
- Trae executor: a longer revision of an earlier plan item no longer slices the streamed delta mid-rune or drops the revised text. The corrected tail is re-emitted at a rune-safe boundary.

## Verification
- `TestTraeTextState_RevisedItemKeepsPrefixAndUTF8` (fails on the previous code: invalid UTF-8 piece `"\xa9"`, missing corrected tail; passes now).
- `go test ./internal/proxy/executor -count=1`, `go vet ./internal/proxy/executor/`, `gofmt -l` clean.
