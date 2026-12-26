// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package guardrails

import "testing"

// A custom rule may legitimately be named "policy_unavailable"; the name must
// not turn its block into an infrastructure failure (451/502 instead of a
// content verdict).
func TestPhase3PolicyUnavailableIsAFieldNotADetectorName(t *testing.T) {
	e := NewEngineWithCustom(nil, ActionBlock, []CustomPattern{{Name: "policy_unavailable", Regex: "hello"}})
	d := e.Scan("hello")
	if d == nil || !d.Blocked() {
		t.Fatalf("custom rule must still block, got %+v", d)
	}
	if d.PolicyUnavailable() {
		t.Fatal("custom detector named policy_unavailable must not read as an infrastructure failure")
	}
	if !FailClosedEngine().Scan("x").PolicyUnavailable() {
		t.Fatal("fail-closed engine must report policy unavailable")
	}
}

func TestPhase3FailClosedEngineBlocksEverything(t *testing.T) {
	e := FailClosedEngine()
	if !e.Enabled() {
		t.Fatal("fail-closed engine must report enabled")
	}
	if d := e.Scan("hello"); d == nil || d.Action != ActionBlock {
		t.Fatalf("Scan action = %v, want block", d)
	}
	if d := e.Scan(""); d == nil || d.Action != ActionBlock {
		t.Fatalf("Scan(empty) action = %v, want block", d)
	}
	if _, d := e.ScanJSON(map[string]any{}); d == nil || d.Action != ActionBlock {
		t.Fatalf("ScanJSON action = %v, want block", d)
	}
}
