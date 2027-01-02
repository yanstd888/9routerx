// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import "testing"

// An existing 9-rune 4+2 mask must keep its identity in stats grouping:
// it used to fall into the <=12 raw-key rule and every distinct short-key
// mask collapsed to the same "s***" bucket.
func TestMaskAPIKeyForStatsRecognizesExistingMasks(t *testing.T) {
	if got := maskAPIKeyForStats("sk-a***od"); got != "sk-a***od" {
		t.Errorf("maskAPIKeyForStats(9-rune mask) = %q, want unchanged", got)
	}
	if got := maskAPIKeyForStats("sk-b***xy"); got != "sk-b***xy" {
		t.Errorf("maskAPIKeyForStats(9-rune mask) = %q, want unchanged", got)
	}
	if got := maskAPIKeyForStats("sk-a••••••••od"); got != "sk-a••••••••od" {
		t.Errorf("maskAPIKeyForStats(bullet mask) = %q, want unchanged", got)
	}
	if got := maskAPIKeyForStats("kid:ka"); got != "" {
		t.Errorf("maskAPIKeyForStats(kid identity) = %q, want empty", got)
	}
	if got := maskAPIKeyForStats("shortkey123"); got != "s***" {
		t.Errorf("maskAPIKeyForStats(raw short key) = %q, want s***", got)
	}
}
