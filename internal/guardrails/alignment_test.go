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

// Tool-call arguments and a refusal are model text too. A policy that never
// sees them cannot mask or block what reaches the client and the tool executor,
// while the buffered path scans every string of the payload.
func TestPayloadTextReadsToolCallArguments(t *testing.T) {
	payload := map[string]any{
		"choices": []any{
			map[string]any{
				"delta": map[string]any{
					"content": "calling ",
					"refusal": "no",
					"tool_calls": []any{
						map[string]any{
							"index":    0,
							"function": map[string]any{"name": "run", "arguments": `{"cmd":"a@b.c"}`},
						},
						map[string]any{
							"index":    1,
							"function": map[string]any{"arguments": "second"},
						},
					},
				},
			},
		},
	}
	want := []string{"calling ", "no", `{"cmd":"a@b.c"}`, "second"}
	if got := payloadText(payload); !reflect.DeepEqual(got, want) {
		t.Fatalf("payloadText = %v, want %v", got, want)
	}

	setPayloadText(payload, []string{"X", "Y", "Z", "W"})
	delta := payload["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
	if delta["content"] != "X" || delta["refusal"] != "Y" {
		t.Errorf("setPayloadText wrote content/refusal %v/%v, want X/Y", delta["content"], delta["refusal"])
	}
	calls := delta["tool_calls"].([]any)
	for i, wantArg := range []string{"Z", "W"} {
		if got := calls[i].(map[string]any)["function"].(map[string]any)["arguments"]; got != wantArg {
			t.Errorf("tool call %d arguments = %v, want %s", i, got, wantArg)
		}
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
