# Mask API keys without revealing short keys whole (PR 888)

## Fixed
- `internal/handlerutil.MaskAPIKey` is idempotent and length-tiered: keys of
  12 runes or fewer collapse to `***`, 13–23 keep a 4+2 reveal and only longer
  keys keep the historical 8+4 shape, so the revealed head and tail can never
  cover the whole key (the old 8+4 reveal overlapped completely on 9–12 rune
  keys).
- `internal/handlerutil.RedactStoredMask` narrows an already-persisted 8+4
  display mask to 4+2 before the dashboard renders it: a stored mask cannot
  say which key length produced it, and a legacy mask of a 9–12 rune key
  disclosed every character. Stored values and ledger identity are left
  untouched because usage rows are keyed by that mask; rotating the key is the
  only way to remove a legacy mask already on disk.

## Verification
- `go test -count=1 ./internal/handlerutil/ ./internal/handlers/dashboard/`
- `gofmt -l internal/handlerutil internal/handlers/dashboard` (empty)
