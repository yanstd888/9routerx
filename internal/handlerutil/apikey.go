// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlerutil

import "strings"

// MaskAPIKey returns the masked form of an API key that is safe to display
// and to group by. It is NOT a ledger identity: reduced masks collide
// between distinct short keys, so quota/budget attribution keys off the
// key row id (db.LedgerKeyID) and treats masks only as historical
// spellings to match.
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
// minted keys are far longer and keep the historical 8+4 shape, so
// existing usage buckets do not split.
func MaskAPIKey(key string) string {
	trimmed := strings.TrimSpace(key)
	// Idempotent: a value already in mask shape (the stored display mask of a
	// hash-only key row, re-masked by ledger readers) passes through. Without
	// this the 15-rune mask of a real key falls into the short-key branch and
	// re-masks to a different spelling, so usage rows stop matching their key.
	if IsMaskedAPIKey(trimmed) {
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

// IsMaskedAPIKey reports whether s is exactly a shape MaskAPIKey produces:
// "***", a 4+2 short-key mask, or the historical 8+4 mask, with no other
// asterisks. Caller-supplied keys containing "*" are rejected at creation
// so a raw key cannot impersonate a mask; readers that hold the key row
// use its stored keyDisplay instead of inferring from shape.
func IsMaskedAPIKey(s string) bool {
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

// LegacyMaskAPIKey reproduces the pre-#888 mask spelling (8 head + 4 tail,
// "***" at 8 runes or fewer) exactly as historical usage rows recorded it.
// It exists only so ledger readers can still match those rows; the 8+4
// reveal discloses 9–12 rune keys whole, so this form must never be
// written, displayed, or used as an identity again.
func LegacyMaskAPIKey(key string) string {
	trimmed := strings.TrimSpace(key)
	if RuneCount(trimmed) <= 8 {
		return "***"
	}
	return RunePrefix(trimmed, 8) + "***" + RuneSuffix(trimmed, 4)
}
