// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package translator

import (
	json "encoding/json/v2"
	"testing"
)

// An agent/subagent call names its prompt and description through aliases the
// downstream tool does not read; the sanitizer folds them into the canonical
// keys and drops provider bookkeeping.
func TestSanitizeToolArgsNormalizesAgentArgs(t *testing.T) {
	out := sanitizeToolArgs("agent", `{"task":"  fix the bug  ","title":"Fix bug","thought":"hidden"}`)
	var args map[string]any
	if err := json.Unmarshal([]byte(out), &args); err != nil {
		t.Fatalf("output is not JSON: %v (%s)", err, out)
	}
	if args["prompt"] != "fix the bug" {
		t.Errorf("prompt = %v, want the trimmed task", args["prompt"])
	}
	if args["description"] != "Fix bug" {
		t.Errorf("description = %v, want the title", args["description"])
	}
	for _, gone := range []string{"task", "title", "thought"} {
		if _, ok := args[gone]; ok {
			t.Errorf("%s survived sanitization: %s", gone, out)
		}
	}
}

// With no prompt or description at all, the description is derived from the
// prompt's first words (or a generic label), never left empty.
func TestSanitizeToolArgsAgentDerivesDescription(t *testing.T) {
	out := sanitizeToolArgs("subagent", `{"prompt":"one two three four five six seven"}`)
	var args map[string]any
	if err := json.Unmarshal([]byte(out), &args); err != nil {
		t.Fatalf("output is not JSON: %v (%s)", err, out)
	}
	if args["description"] != "one two three four five" {
		t.Errorf("description = %v, want the first five words", args["description"])
	}
}
