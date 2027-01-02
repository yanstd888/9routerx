// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlerutil

import (
	"strings"
	"testing"
)

// A mask must never disclose the whole key: the old 8-head + 4-tail reveal
// overlapped completely on 9–12 rune keys.
func TestMaskAPIKeyNeverRevealsWholeKey(t *testing.T) {
	for _, key := range []string{
		"a", "12345678", "123456789", "123456789012", // <=12: fixed sentinel
	} {
		if got := MaskAPIKey(key); got != "***" {
			t.Errorf("MaskAPIKey(%q) = %q, want ***", key, got)
		}
	}
	short := "sk-1234567890ab" // 15 runes: 13–23 tier reveals 4 head + 2 tail
	if got, want := MaskAPIKey(short), "sk-1***ab"; got != want {
		t.Errorf("MaskAPIKey(%q) = %q, want %q", short, got, want)
	}
	long := "sk-" + strings.Repeat("0123456789", 3) + "cdef" // 37 runes
	if got, want := MaskAPIKey(long), long[:8]+"***"+long[len(long)-4:]; got != want {
		t.Errorf("MaskAPIKey(long) = %q, want historical %q", got, want)
	}
	// Idempotent: re-masking a mask returns it unchanged, at every shape.
	// Ledger readers pass the stored display mask of hash-only rows back
	// through MaskAPIKey; a different spelling would orphan their usage.
	for _, key := range []string{"a", short, long} {
		masked := MaskAPIKey(key)
		if again := MaskAPIKey(masked); again != masked {
			t.Errorf("MaskAPIKey(MaskAPIKey(%q)) = %q, want %q", key, again, masked)
		}
	}
	// No length may reveal every character between head and tail.
	for n := 1; n <= 40; n++ {
		key := strings.Repeat("x", n-1) + "y"
		masked := MaskAPIKey(key)
		revealed := len(strings.ReplaceAll(masked, "*", ""))
		if n > 3 && revealed >= n {
			t.Errorf("MaskAPIKey(len=%d) = %q reveals %d chars", n, masked, revealed)
		}
	}
}

// A stored 8+4 mask cannot be told apart from the historical short-key mask,
// which covered whole 9–12 rune keys; display narrows it to 4+2 while the
// stored value (and so ledger identity) stays untouched.
func TestRedactStoredMask(t *testing.T) {
	longMask := strings.Repeat("h", 8) + "***" + strings.Repeat("t", 4)
	if got, want := RedactStoredMask(longMask), "hhhh***tt"; got != want {
		t.Errorf("RedactStoredMask(%q) = %q, want %q", longMask, got, want)
	}
	for _, mask := range []string{"***", "abcd***ef", "short"} {
		if got := RedactStoredMask(mask); got != mask {
			t.Errorf("RedactStoredMask(%q) = %q, want unchanged", mask, got)
		}
	}
}
