// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and
// modifications by the maintainers — https://t.me/aiclub_id
package executor

import (
	"strings"
	"testing"
)

// fullEvent builds a "full" WS event whose sections carry the given texts.
func fullEvent(texts ...string) map[string]any {
	sections := make([]any, 0, len(texts))
	for _, text := range texts {
		sections = append(sections, map[string]any{
			"view_model": map[string]any{
				"primitive": map[string]any{"text": text},
			},
		})
	}
	return map[string]any{
		"type":     "full",
		"response": map[string]any{"sections": sections},
	}
}

func TestMetaWSAccumulateFullSnapshots(t *testing.T) {
	cases := []struct {
		name   string
		events []map[string]any
		want   string
	}{
		{
			name:   "prefix extension streams only the suffix",
			events: []map[string]any{fullEvent("Hello"), fullEvent("Hello world")},
			want:   "Hello world",
		},
		{
			name:   "rewritten snapshot does not duplicate",
			events: []map[string]any{fullEvent("Hello"), fullEvent("Hi")},
			want:   "Hi",
		},
		{
			name:   "only the first text-bearing section is used",
			events: []map[string]any{fullEvent("Hello", "Second")},
			want:   "Hello",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var r metaWSChatResult
			r.accumulate(tc.events)
			if got := strings.Join(r.deltas, ""); got != tc.want {
				t.Fatalf("joined deltas = %q, want %q (deltas %q)", got, tc.want, r.deltas)
			}
			if r.content != tc.want {
				t.Fatalf("content = %q, want %q", r.content, tc.want)
			}
		})
	}
}
