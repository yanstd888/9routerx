// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package guardrails

import (
	"reflect"
	"testing"
)

// Anthropic streams carry text inside a delta OBJECT, not a bare string: a
// string-only reader never saw the text, so a policy neither masked nor
// blocked it.
func TestPayloadTextReadsAnthropicDeltaObject(t *testing.T) {
	payload := map[string]any{
		"type": "content_block_delta",
		"delta": map[string]any{
			"type":         "text_delta",
			"text":         "mail me at a@b.c",
			"thinking":     "hmm",
			"partial_json": `{"cmd":"ls"}`,
		},
	}
	want := []string{"mail me at a@b.c", "hmm", `{"cmd":"ls"}`}
	if got := payloadText(payload); !reflect.DeepEqual(got, want) {
		t.Fatalf("payloadText = %v, want %v", got, want)
	}

	setPayloadText(payload, []string{"X", "Y", "Z"})
	delta := payload["delta"].(map[string]any)
	if delta["text"] != "X" || delta["thinking"] != "Y" || delta["partial_json"] != "Z" {
		t.Errorf("setPayloadText wrote %v, want X/Y/Z", delta)
	}
}

// A policy may name one detector instead of a group. The engine runs groups,
// so the name has to resolve to its group or the policy silently runs nothing.
func TestResolveDetectorNamesMapsSingleDetectorToGroup(t *testing.T) {
	if got := resolveDetectorNames([]string{"email"}); !reflect.DeepEqual(got, []string{"pii"}) {
		t.Errorf("email resolved to %v, want [pii]", got)
	}
	if got := resolveDetectorNames([]string{"jailbreak_dan"}); !reflect.DeepEqual(got, []string{"injection"}) {
		t.Errorf("jailbreak_dan resolved to %v, want [injection]", got)
	}
	if got := resolveDetectorNames([]string{"email", "ipv4", "pii"}); !reflect.DeepEqual(got, []string{"pii"}) {
		t.Errorf("duplicates resolved to %v, want [pii]", got)
	}
	if got := resolveDetectorNames([]string{"not_a_detector"}); !reflect.DeepEqual(got, []string{"not_a_detector"}) {
		t.Errorf("unknown name resolved to %v, want passthrough", got)
	}
}
