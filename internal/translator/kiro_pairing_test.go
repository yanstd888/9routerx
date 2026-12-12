// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package translator

import (
	"testing"
)

func TestOpenAIToKiro_TrailingAssistantKeepsToolPairing(t *testing.T) {
	body := []byte(`{"messages":[
		{"role":"user","content":"weather?"},
		{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":"sunny"},
		{"role":"assistant","content":"all done"}
	]}`)
	out, err := OpenAIToKiro(body, KiroTranslateOptions{Model: "m"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cs := decodeKiro(t, out)["conversationState"].(map[string]any)

	type turn struct{ uses, results []string }
	var turns []turn
	collect := func(uim, arm map[string]any) turn {
		var tt turn
		if arm != nil {
			uses, _ := arm["toolUses"].([]any)
			for _, u := range uses {
				tt.uses = append(tt.uses, u.(map[string]any)["toolUseId"].(string))
			}
		}
		if uim != nil {
			ctx, _ := uim["userInputMessageContext"].(map[string]any)
			res, _ := ctx["toolResults"].([]any)
			for _, r := range res {
				tt.results = append(tt.results, r.(map[string]any)["toolUseId"].(string))
			}
		}
		return tt
	}
	hist, _ := cs["history"].([]any)
	for _, h := range hist {
		hm := h.(map[string]any)
		uim, _ := hm["userInputMessage"].(map[string]any)
		arm, _ := hm["assistantResponseMessage"].(map[string]any)
		turns = append(turns, collect(uim, arm))
	}
	cur, _ := cs["currentMessage"].(map[string]any)["userInputMessage"].(map[string]any)
	turns = append(turns, collect(cur, nil))

	for i, tt := range turns {
		if len(tt.uses) == 0 {
			continue
		}
		next := map[string]bool{}
		if i+1 < len(turns) {
			for _, id := range turns[i+1].results {
				next[id] = true
			}
		}
		for _, id := range tt.uses {
			if !next[id] {
				t.Errorf("turn %d tool_use %q has no tool_result in the next turn", i, id)
			}
		}
	}
}

// An unanswered tool_use (the call never returned) would otherwise reach Kiro
// as TOOL_USE_RESULT_MISMATCH. It must be answered with an error result.
func TestOpenAIToKiro_UnansweredToolCallGetsErrorResult(t *testing.T) {
	body := []byte(`{"messages":[
		{"role":"user","content":"weather?"},
		{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{}"}}]},
		{"role":"user","content":"never mind"}
	]}`)
	out, err := OpenAIToKiro(body, KiroTranslateOptions{Model: "m"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cs := decodeKiro(t, out)["conversationState"].(map[string]any)
	hist, _ := cs["history"].([]any)
	cur, _ := cs["currentMessage"].(map[string]any)["userInputMessage"].(map[string]any)
	turns := append([]any{}, hist...)
	turns = append(turns, map[string]any{"userInputMessage": cur})

	for i, h := range turns {
		arm, ok := h.(map[string]any)["assistantResponseMessage"].(map[string]any)
		if !ok {
			continue
		}
		uses, _ := arm["toolUses"].([]any)
		if len(uses) == 0 {
			continue
		}
		if i+1 >= len(turns) {
			t.Fatalf("assistant turn with toolUses is the last turn")
		}
		next, _ := turns[i+1].(map[string]any)["userInputMessage"].(map[string]any)
		ctx, _ := next["userInputMessageContext"].(map[string]any)
		res, _ := ctx["toolResults"].([]any)
		if len(res) != len(uses) {
			t.Fatalf("turn %d: %d toolUses but %d results", i, len(uses), len(res))
		}
		if r := res[0].(map[string]any); r["toolUseId"] != "call_1" || r["status"] != "error" {
			t.Errorf("expected error result for call_1, got %v", r)
		}
	}
}

// A toolResult with no matching toolUse, and a toolUse followed by another
// assistant turn, both break Kiro's contract. The repair has to drop the first
// and fill in the second.
func TestRepairKiroToolPairing(t *testing.T) {
	asst := func(content string, uses ...string) map[string]any {
		arm := map[string]any{"content": content}
		if len(uses) > 0 {
			var arr []any
			for _, id := range uses {
				arr = append(arr, map[string]any{"toolUseId": id, "name": "T", "input": map[string]any{}})
			}
			arm["toolUses"] = arr
		}
		return map[string]any{"assistantResponseMessage": arm}
	}
	user := func(content string, results ...string) map[string]any {
		uim := map[string]any{"content": content, "modelId": "m"}
		if len(results) > 0 {
			var arr []any
			for _, id := range results {
				arr = append(arr, map[string]any{"toolUseId": id, "status": "success"})
			}
			uim["userInputMessageContext"] = map[string]any{"toolResults": arr}
		}
		return map[string]any{"userInputMessage": uim}
	}
	resultIDs := func(turn map[string]any) []string {
		ctx, _ := turn["userInputMessage"].(map[string]any)["userInputMessageContext"].(map[string]any)
		arr, _ := ctx["toolResults"].([]any)
		var out []string
		for _, r := range arr {
			out = append(out, r.(map[string]any)["toolUseId"].(string))
		}
		return out
	}

	turns := []map[string]any{
		user("hi"),
		asst("", "a1", "a2"),
		asst("assistant again"), // no user turn in between
		user("thanks", "ghost"), // result that answers nothing
		asst("", "b1"),
		user("ok", "b1", "stray"),
	}
	got := repairKiroToolPairing(turns)

	if len(got) != len(turns)+1 {
		t.Fatalf("expected one inserted user turn, got %d turns", len(got))
	}
	if r := resultIDs(got[2]); len(r) != 2 || r[0] == "" || r[1] == "" {
		t.Fatalf("assistant turn a1/a2 should be followed by two placeholder results, got %v", r)
	}
	if got[2]["userInputMessage"].(map[string]any)["content"] != kiroToolResultsPlaceholder {
		t.Errorf("synthetic turn should carry %q", kiroToolResultsPlaceholder)
	}
	if r := resultIDs(got[4]); len(r) != 0 {
		t.Errorf("a toolResult answering nothing must be dropped, got %v", r)
	}
	if r := resultIDs(got[6]); len(r) != 1 || r[0] != "b1" {
		t.Errorf("stray result must be dropped and b1 kept, got %v", r)
	}
	// The original turns must be untouched where they were already valid.
	if c := got[0]["userInputMessage"].(map[string]any)["content"]; c != "hi" {
		t.Errorf("user content altered: %v", c)
	}
}
