// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package guardrails

import "testing"

// An unreadable policy must block, including payloads with no strings to walk.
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
