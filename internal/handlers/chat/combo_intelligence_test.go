// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"reflect"
	"testing"
)

// TestApplyComboStrategy_intelligence pins the intelligence strategy: the
// combo's members are re-ranked by the model intelligence table (strongest
// first) on every call, unknown models sort last and the caller receives a
// fresh slice rather than the shared backing array.
func TestApplyComboStrategy_intelligence(t *testing.T) {
	h := NewChatHandler(nil)
	models := []string{"zzz/unknown", "gemini-4-carbon", "claude-fable-5.2", "gemini-4-neon"}
	want := []string{"claude-fable-5.2", "gemini-4-neon", "gemini-4-carbon", "zzz/unknown"}

	for i := 0; i < 3; i++ {
		got := h.ApplyComboStrategy("intelligence", models, "intel-combo", 1)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("call %d: got %v, want %v", i+1, got, want)
		}
		if len(got) > 0 && &got[0] == &models[0] {
			t.Fatal("intelligence returned the same backing array, not a copy")
		}
	}
}

// TestRouteComboModels_intelligence pins the shared chat/messages dispatcher:
// the intelligence strategy re-ranks the combo at routing time instead of
// walking the stored order.
func TestRouteComboModels_intelligence(t *testing.T) {
	h := NewChatHandler(nil)
	body := []byte(`{"model":"combo-name","messages":[{"role":"user","content":"hello"}]}`)
	models := []string{"zzz/unknown", "gemini-4-carbon", "claude-fable-5.2"}
	want := []string{"claude-fable-5.2", "gemini-4-carbon", "zzz/unknown"}
	_, got := h.routeComboModels(t.Context(), body, models, "intelligence", "intel-combo", 1)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("routeComboModels(intelligence) = %v, want %v", got, want)
	}
}
