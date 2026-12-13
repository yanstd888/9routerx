// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"fmt"
	"testing"
	"time"
)

func TestRepairToolCallIDsInMap(t *testing.T) {
	t.Run("pairs missing tool_call_id with assistant tool call", func(t *testing.T) {
		body := map[string]any{
			"messages": []any{
				map[string]any{
					"role": "assistant",
					"tool_calls": []any{
						map[string]any{"id": "call_123", "type": "function", "function": map[string]any{"name": "bash"}},
					},
				},
				map[string]any{
					"role":    "tool",
					"content": "output text",
					// tool_call_id is missing!
				},
			},
		}

		repairToolCallIDsInMap(body)

		msgs := body["messages"].([]any)
		toolMsg := msgs[1].(map[string]any)
		if toolMsg["tool_call_id"] != "call_123" {
			t.Errorf("expected tool_call_id 'call_123', got %v", toolMsg["tool_call_id"])
		}
	})

	t.Run("preserves existing tool_call_id when already matching", func(t *testing.T) {
		body := map[string]any{
			"messages": []any{
				map[string]any{
					"role": "assistant",
					"tool_calls": []any{
						map[string]any{"id": "call_existing", "type": "function", "function": map[string]any{"name": "bash"}},
					},
				},
				map[string]any{
					"role":         "tool",
					"tool_call_id": "call_existing",
					"content":      "output text",
				},
			},
		}

		repairToolCallIDsInMap(body)

		msgs := body["messages"].([]any)
		toolMsg := msgs[1].(map[string]any)
		if toolMsg["tool_call_id"] != "call_existing" {
			t.Errorf("expected 'call_existing', got %v", toolMsg["tool_call_id"])
		}
	})

	t.Run("mints fallback id for orphan tool message", func(t *testing.T) {
		body := map[string]any{
			"messages": []any{
				map[string]any{
					"role":    "tool",
					"content": "orphan output",
				},
			},
		}

		repairToolCallIDsInMap(body)

		msgs := body["messages"].([]any)
		toolMsg := msgs[0].(map[string]any)
		if id, ok := toolMsg["tool_call_id"].(string); !ok || id == "" {
			t.Errorf("expected minted tool_call_id, got %v", toolMsg["tool_call_id"])
		}
	})
}

// A crafted body can pair tens of thousands of assistant tool calls with tool
// messages answered in reverse order. Repair must stay linear in the message
// count; scanning and splicing the pending id slice per tool message was
// quadratic and burned the shared gateway's CPU.
func TestRepairToolCallIDsInMapLinearWork(t *testing.T) {
	const n = 60000
	msgs := make([]any, 0, 2*n)
	for i := 0; i < n; i++ {
		msgs = append(msgs, map[string]any{
			"role": "assistant",
			"tool_calls": []any{
				map[string]any{"id": fmt.Sprintf("call_%d", i), "type": "function", "function": map[string]any{"name": "run"}},
			},
		})
	}
	for i := n - 1; i >= 0; i-- {
		msgs = append(msgs, map[string]any{
			"role":         "tool",
			"tool_call_id": fmt.Sprintf("call_%d", i),
			"content":      "ok",
		})
	}
	body := map[string]any{"messages": msgs}

	start := time.Now()
	repairToolCallIDsInMap(body)
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("repairing %d tool messages took %s, want linear work", n, elapsed)
	}
	for _, m := range body["messages"].([]any)[n:] {
		if id, _ := m.(map[string]any)["tool_call_id"].(string); id == "" {
			t.Fatal("tool message lost its tool_call_id")
		}
	}
}
