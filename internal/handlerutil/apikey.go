// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlerutil

import "strings"

// MaskAPIKey returns the form of an API key that is safe to persist and display.
//
// The tail is kept because every key an instance mints shares the same
// `sk-{machineId}` prefix, so a prefix-only mask collapses a whole team key set
// into one row in the usage breakdown. Upstream made the same change
// (open-sse/../src/lib/db/repos/usageRepo.js maskApiKey, v0.5.91).
//
// Keys too short to have a distinguishing tail collapse to a fixed "***" — they
// are never real keys, and the previous "***" sentinel is kept so existing
// no-key usage rows stay in the same bucket instead of splitting. The
// revealed head+tail must never cover the whole key: at 9–12 runes the
// old 8+4 reveal overlapped and disclosed every character, and below 24
// runes a shorter 4+2 reveal keeps less than half the key visible. Real
// minted keys are far longer and keep the historical 8+4 shape; stored
// masks from older rows pass through unchanged (see isMaskedAPIKey).
func MaskAPIKey(key string) string {
	trimmed := strings.TrimSpace(key)
	// Idempotent: a value already in mask shape (the stored display mask of a
	// hash-only key row, re-masked by ledger readers) passes through. Without
	// this the 15-rune mask of a real key falls into the short-key branch and
	// re-masks to a different spelling, so usage rows stop matching their key.
	if isMaskedAPIKey(trimmed) {
		return trimmed
	}
	switch n := RuneCount(trimmed); {
	case n <= 12:
		return "***"
	case n < 24:
		return RunePrefix(trimmed, 4) + "***" + RuneSuffix(trimmed, 2)
	default:
		return RunePrefix(trimmed, 8) + "***" + RuneSuffix(trimmed, 4)
	}
}

// RedactStoredMask narrows a stored display mask before it is rendered.
//
// The historical 8+4 mask is indistinguishable from the current long-key
// mask, and on a 9–12 rune key it covered every character. Since the mask
// alone cannot say which key length produced it, any 8+4 mask is reduced to
// the 4+2 shape at display time. Ledger identity keeps the stored mask: usage
// rows are keyed by it, so rewriting it would orphan them; rotating the key is
// the only way to remove an already-persisted legacy mask.
func RedactStoredMask(mask string) string {
	head, tail, ok := strings.Cut(mask, "***")
	if !ok || strings.Contains(head, "*") || strings.Contains(tail, "*") {
		return mask
	}
	if RuneCount(head) != 8 || RuneCount(tail) != 4 {
		return mask
	}
	return RunePrefix(head, 4) + "***" + RuneSuffix(tail, 2)
}

// isMaskedAPIKey reports whether s is exactly a shape MaskAPIKey produces:
// "***", a 4+2 short-key mask, or the historical 8+4 mask, with no other
// asterisks. A real key cannot collide: minted keys carry no asterisks.
func isMaskedAPIKey(s string) bool {
	if s == "***" {
		return true
	}
	head, tail, ok := strings.Cut(s, "***")
	if !ok || strings.Contains(tail, "*") || strings.Contains(head, "*") {
		return false
	}
	switch RuneCount(head) {
	case 4:
		return RuneCount(tail) == 2
	case 8:
		return RuneCount(tail) == 4
	}
	return false
}
