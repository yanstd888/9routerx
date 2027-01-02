## Fixed

- `MaskAPIKey` no longer discloses short keys whole: keys of 9–12 runes were fully revealed by the old 8-head + 4-tail overlap and now collapse to `***`, keys under 24 runes reveal only 4+2, and long minted keys keep the historical 8+4 shape so existing usage buckets do not split. Masking is also idempotent — a value already in mask shape (the stored display mask of a hash-only API key row) passes through unchanged, so ledger readers matching usage rows by mask no longer orphan a hash-only key's spend.

## Verification

- `go test ./internal/handlerutil/` — `TestMaskAPIKeyNeverRevealsWholeKey` (new) and `TestMaskAPIKeyStaysValidUTF8` pass.
