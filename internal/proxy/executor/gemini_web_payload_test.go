// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import "testing"

// TestGeminiWebParseModelRegistryShortPayload covers registry payloads that end
// right after the model list: the tier and capacity flag fields are optional and
// must not be indexed past the end of the array.
func TestGeminiWebParseModelRegistryShortPayload(t *testing.T) {
	models := []any{[]any{"gemini-3-pro"}}
	payload := func(length int) []any {
		arr := make([]any, length)
		arr[15] = models
		return arr
	}
	cases := []struct {
		name  string
		input any
		ok    bool
	}{
		{name: "15 elements, no model list", input: make([]any, 15), ok: false},
		{name: "16 elements, ends after model list", input: payload(16), ok: true},
		{name: "17 elements, ends after tier flags", input: payload(17), ok: true},
		{name: "18 elements, both flag fields", input: payload(18), ok: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, _, ok := geminiWebParseModelRegistry(tc.input)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if ok && len(got) != 1 {
				t.Fatalf("models = %d, want 1", len(got))
			}
		})
	}
}
