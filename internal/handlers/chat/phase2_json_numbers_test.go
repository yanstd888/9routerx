// 9RouterX — test for the Phase 2 OCR findings: decode→mutate→re-marshal lanes
// must preserve integers above 2^53.
package chat

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

const phase2BigNumber = "9007199254740993"

func TestPhase2CodexFastModePreservesLargeInteger(t *testing.T) {
	in := []byte(`{"model":"openai/gpt-6.1-sol(fast)","seed":` + phase2BigNumber + `}`)
	out, modified := ApplyCodexFastMode(context.Background(), in, "openai", nil)
	if !modified {
		t.Fatal("expected model suffix to modify the body")
	}
	if !bytes.Contains(out, []byte(phase2BigNumber)) {
		t.Fatalf("large integer changed: %s", out)
	}

	pass := []byte(`{"model":"gpt-4o","seed":` + phase2BigNumber + `}`)
	got, modified := ApplyCodexFastMode(context.Background(), pass, "claude", nil)
	if modified || !bytes.Equal(got, pass) {
		t.Fatalf("untouched provider must return the body byte-for-byte: %s", got)
	}
}

func TestPhase2ClaudeCloakingPreservesLargeInteger(t *testing.T) {
	in := []byte(`{"model":"claude-3-opus-20240229","seed":` + phase2BigNumber + `,"messages":[{"role":"user","content":"hello"}]}`)
	out := applyClaudeCloaking(in, "oauth-token-123", "sess-1")
	if !bytes.Contains(out, []byte(phase2BigNumber)) {
		t.Fatalf("large integer changed: %s", out)
	}
}

func TestPhase2ToolRepairPreservesLargeInteger(t *testing.T) {
	in := []byte(`{"seed":` + phase2BigNumber + `,"messages":[{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"bash"}}]},{"role":"tool","content":"ok"}]}`)
	out := repairToolCallIDsInJSON(in)
	if !bytes.Contains(out, []byte(phase2BigNumber)) {
		t.Fatalf("large integer changed: %s", out)
	}
	if !bytes.Contains(out, []byte(`"tool_call_id":"call_1"`)) {
		t.Fatalf("tool_call_id was not repaired: %s", out)
	}

	pass := []byte(`{"seed":` + phase2BigNumber + `}`)
	if got := repairToolCallIDsInJSON(pass); !bytes.Equal(got, pass) {
		t.Fatalf("body without messages must pass through unchanged: %s", got)
	}
}

func TestPhase2LegacyMediaPreservesLargeInteger(t *testing.T) {
	in := []byte(`{"seed":` + phase2BigNumber + `,"messages":[{"role":"system","content":"sys"},{"role":"user","content":[{"type":"text","text":"pic"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]},{"role":"assistant","content":"cat"},{"role":"user","content":"poem"}]}`)
	out := maybeStripLegacyMediaBytes(in, []string{"cust/text-only-model"})
	if bytes.Equal(out, in) {
		t.Fatal("expected legacy media to be stripped")
	}
	if !bytes.Contains(out, []byte(phase2BigNumber)) {
		t.Fatalf("large integer changed: %s", out)
	}
	if bytes.Contains(out, []byte("image_url")) {
		t.Fatalf("old media survived: %s", out)
	}

	pass := []byte(`{"seed":` + phase2BigNumber + `,"messages":[{"role":"user","content":"hello"}]}`)
	if got := maybeStripLegacyMediaBytes(pass, []string{"cust/text-only-model"}); !bytes.Equal(got, pass) {
		t.Fatalf("body without legacy media must pass through unchanged: %s", got)
	}
}

func TestPhase2CapacityHistoryPreservesLargeInteger(t *testing.T) {
	long := strings.Repeat("x", 400)
	in := []byte(fmt.Sprintf(`{"seed":%s,"messages":[{"role":"system","content":"sys"},{"role":"user","content":%q},{"role":"assistant","content":%q},{"role":"user","content":"latest"}]}`, phase2BigNumber, long, long))
	out := stripHistoryForContext(in, 100)
	if bytes.Equal(out, in) {
		t.Fatal("expected the history to be trimmed")
	}
	if !bytes.Contains(out, []byte(phase2BigNumber)) {
		t.Fatalf("large integer changed: %s", out)
	}
}

func TestPhase2AdapterTrimmedMapPreservesLargeInteger(t *testing.T) {
	long := strings.Repeat("x", 700000)
	req := map[string]any{
		"seed": int64(9007199254740993),
		"messages": []any{
			map[string]any{"role": "system", "content": "sys"},
			map[string]any{"role": "user", "content": long},
			map[string]any{"role": "user", "content": "latest"},
		},
	}
	out, err := adapterTrimmedMap(req, "test/model", []string{"test/model"})
	if err != nil {
		t.Fatalf("adapterTrimmedMap: %v", err)
	}
	if got := fmt.Sprint(out["seed"]); got != phase2BigNumber {
		t.Fatalf("seed = %s, want %s", got, phase2BigNumber)
	}
}

func TestPhase2ForwardStrictToolSchemasPreservesLargeInteger(t *testing.T) {
	in := []byte(`{"model":"gpt-4o","seed":` + phase2BigNumber + `,"tools":[{"type":"function","function":{"name":"query_collection","parameters":{"type":"object","properties":{"collection":{"type":"string","pattern":"^(?![0-9])(?=.*[a-z]).*$"}}}}}]}`)
	out, _ := normalizeStrictToolSchemas(in, "openai")
	if bytes.Equal(out, in) {
		t.Fatal("expected the lookaround pattern to be stripped")
	}
	if !bytes.Contains(out, []byte(phase2BigNumber)) {
		t.Fatalf("large integer changed: %s", out)
	}
	if bytes.Contains(out, []byte("(?![0-9])")) {
		t.Fatalf("lookaround survived: %s", out)
	}

	pass := []byte(`{"model":"gpt-4o","seed":` + phase2BigNumber + `}`)
	if got, _ := normalizeStrictToolSchemas(pass, "openai"); !bytes.Equal(got, pass) {
		t.Fatalf("body without tools must pass through unchanged: %s", got)
	}
}
