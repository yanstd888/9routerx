// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import "testing"

// TestGeminiWebRotationRecoverContainsAPanic pins the detached rotation loop's
// fail-open contract: it has no caller to return to, so a panic there must be
// recovered or the whole gateway process ends.
func TestGeminiWebRotationRecoverContainsAPanic(t *testing.T) {
	returned := false
	func() {
		defer func() { returned = true }()
		func() {
			defer geminiWebRotationRecover()
			panic("rotation boom")
		}()
	}()
	if !returned {
		t.Fatal("the panic escaped the rotation recover")
	}
}
