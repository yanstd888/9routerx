// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	json "encoding/json/v2"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestBuildResponsesBody_RepairMissingCallID(t *testing.T) {
	// Case 1: Responses input[] where function_call_output lost call_id (PR #4090)
	rawInput := []byte(`{
		"model": "muse-spark-1.3-contributor-free",
		"input": [
			{"type": "message", "role": "user", "content": [{"type": "input_text", "text": "run command"}]},
			{"type": "function_call", "call_id": "call_abc123", "name": "shell", "arguments": "{}"},
			{"type": "function_call_output", "output": "command success"}
		]
	}`)

	transformed, _, err := buildResponsesBody(rawInput)
	if err != nil {
		t.Fatalf("buildResponsesBody failed: %v", err)
	}

	var parsed map[string]any
	if err := json.Unmarshal(transformed, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	inputList := parsed["input"].([]any)
	outputItem := inputList[2].(map[string]any)
	if outputItem["call_id"] != "call_abc123" {
		t.Errorf("expected function_call_output to be repaired with 'call_abc123', got %v", outputItem["call_id"])
	}

	// Case 2: OpenAI messages format where tool role message lost tool_call_id
	rawMessages := []byte(`{
		"model": "muse-spark-1.3-contributor-free",
		"messages": [
			{"role": "user", "content": "run command"},
			{"role": "assistant", "tool_calls": [{"id": "call_xyz789", "type": "function", "function": {"name": "shell", "arguments": "{}"}}]},
			{"role": "tool", "content": "command success"}
		]
	}`)

	transformedMsgs, _, err := buildResponsesBody(rawMessages)
	if err != nil {
		t.Fatalf("buildResponsesBody messages failed: %v", err)
	}

	var parsedMsgs map[string]any
	_ = json.Unmarshal(transformedMsgs, &parsedMsgs)
	inMsgs := parsedMsgs["input"].([]any)
	// Last item should be function_call_output with call_id: call_xyz789
	lastItem := inMsgs[len(inMsgs)-1].(map[string]any)
	if lastItem["type"] != "function_call_output" {
		t.Fatalf("expected last item to be function_call_output, got %v", lastItem["type"])
	}
	if lastItem["call_id"] != "call_xyz789" {
		t.Errorf("expected call_id 'call_xyz789', got %v", lastItem["call_id"])
	}
}

// TestRepairResponsesCallIDsStaysLinear measures the pairing at two sizes: a
// scan of the pending list per output grows quadratically, a lookup does not.
func TestRepairResponsesCallIDsStaysLinear(t *testing.T) {
	measure := func(n int) float64 {
		inList := make([]any, 0, 2*n)
		for i := 0; i < n; i++ {
			inList = append(inList, map[string]any{
				"type": "function_call", "call_id": fmt.Sprintf("%064d", i),
			})
		}
		missing := strings.Repeat("z", maxCallIDLen)
		for i := 0; i < n; i++ {
			inList = append(inList, map[string]any{
				"type": "function_call_output", "call_id": missing,
			})
		}
		return measureNsPerOp(func() { repairResponsesCallIDs(inList) })
	}
	measure(1024) // warm up
	large := measure(131072)
	// The map lookup is O(1) per item; the quadratic scan took seconds at
	// this size. The bound is generous so only a complexity regression, not
	// a slow machine, can cross it.
	if budget := float64(200 * time.Millisecond); large > budget {
		t.Fatalf("pairing 131072 items took %.0f ns, want under %.0f", large, budget)
	}
}
