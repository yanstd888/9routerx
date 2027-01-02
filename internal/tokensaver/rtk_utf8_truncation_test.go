// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package tokensaver

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Character truncation must snap back to a rune boundary: cutting at a raw
// byte offset in multibyte text leaves invalid UTF-8, which JSON marshaling
// then replaces with U+FFFD in the model context.
func TestRTKCharTruncationKeepsValidUTF8(t *testing.T) {
	out := CompressTextWithCommand(strings.Repeat("é", 60000), "journalctl -u gateway", RTKConfig{MaxChars: 99999, MaxLines: 100000})
	if !strings.Contains(out, "output truncated") {
		t.Fatalf("expected char truncation to trigger, got %d bytes", len(out))
	}
	if !utf8.ValidString(out) {
		t.Fatalf("truncated output is not valid UTF-8, tail: %q", out[len(out)-64:])
	}
}
