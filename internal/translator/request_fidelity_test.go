// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package translator

import (
	json "encoding/json/v2"
	"testing"
)

// top_p and stop_sequences are part of Claude's request contract; dropping
// them changed sampling and ignored an explicit stop.
func TestTranslateClaudeToOpenAICarriesSamplingFields(t *testing.T) {
	out, err := TranslateClaudeToOpenAI([]byte(`{"model":"deepseek-v4-flash","max_tokens":128,"top_p":0.9,"stop_sequences":["END",""]}`))
	if err != nil {
		t.Fatalf("TranslateClaudeToOpenAI: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("output is not JSON: %v (%s)", err, out)
	}
	if got["top_p"] != 0.9 {
		t.Errorf("top_p = %v, want 0.9", got["top_p"])
	}
	stop, _ := got["stop"].([]any)
	if len(stop) != 1 || stop[0] != "END" {
		t.Errorf("stop = %v, want [END] (empty members dropped)", got["stop"])
	}
	if got["max_tokens"] != float64(128) {
		t.Errorf("max_tokens = %v, want 128", got["max_tokens"])
	}
}

// An invalid max_tokens is omitted rather than forwarded: the upstream's own
// default is better than a rejected request.
func TestTranslateClaudeToOpenAIRejectsInvalidMaxTokens(t *testing.T) {
	for _, raw := range []string{`0`, `-5`, `1.5`, `"128"`, `null`} {
		out, err := TranslateClaudeToOpenAI([]byte(`{"model":"m","max_tokens":` + raw + `}`))
		if err != nil {
			t.Fatalf("max_tokens %s: %v", raw, err)
		}
		var got map[string]any
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("max_tokens %s: output is not JSON: %v (%s)", raw, err, out)
		}
		if v, ok := got["max_tokens"]; ok {
			t.Errorf("max_tokens %s was forwarded as %v", raw, v)
		}
		if v, ok := got["max_completion_tokens"]; ok {
			t.Errorf("max_tokens %s was forwarded as max_completion_tokens %v", raw, v)
		}
	}
}
