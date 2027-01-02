// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"os"
	"strings"
	"testing"
)

// TestAccountSelectionConsultsBurnin guards triage 375: ShouldDispatch had no
// production caller, so burn-in never reduced traffic and its entries never
// expired. Selection must consult it before spending a request on an account.
func TestAccountSelectionConsultsBurnin(t *testing.T) {
	src, err := os.ReadFile("fallback.go")
	if err != nil {
		t.Fatalf("read fallback.go: %v", err)
	}
	if !strings.Contains(string(src), "resilience.BurninShouldDispatch(connObj.ID)") {
		t.Fatal("handleAccountFallback never consults burn-in ShouldDispatch: the gating state machine is dead code")
	}
}
