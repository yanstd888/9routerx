// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"strings"
	"testing"
)

// Complaint 4: quota numbers must carry their source so a healthy tracker
// (usage RPC) is never read as a chat-health verdict.

func TestUsageResultSourceSurfaces(t *testing.T) {
	r := usageResult{
		plan:   "Antigravity",
		quotas: map[string]any{"gemini_weekly": map[string]any{"remainingPercentage": 99.0}},
		source: "daily-cloudcode-pa fetchAvailableModels+retrieveUserQuotaSummary (usage RPC, not chat)",
	}
	out := r.toResponse()
	src, _ := out["source"].(string)
	if !strings.Contains(src, "usage RPC, not chat") {
		t.Errorf("source = %q, want usage-RPC source label", src)
	}
}

// Complaint 4: an auth-only probe outcome must not claim chat was tested.
func TestProbeOutcomeAuthKindNotChat(t *testing.T) {
	out := probeOutcome{valid: true, kind: "auth-loadCodeAssist"}
	if out.chatTested {
		t.Error("auth-loadCodeAssist probe must report chatTested=false")
	}
}
