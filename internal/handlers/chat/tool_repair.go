// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"fmt"
	json "github.com/yanstd888/9routerx/internal/fastjson"
)

// repairToolCallIDsInMap ensures every role: "tool" message has a valid tool_call_id (PR #4090).
// Strict upstreams (NVIDIA, OpenAI, Antigravity) reject requests with HTTP 400 when tool_call_id is missing.
func repairToolCallIDsInMap(body map[string]any) {
	msgs, ok := body["messages"].([]any)
	if !ok || len(msgs) == 0 {
		return
	}
	// Pending ids are held in insertion order with O(1) removal: a slice of
	// ids plus, per id, the FIFO positions of its still-pending occurrences.
	// Scanning and splicing the slice for every tool message made a crafted
	// 10 MB body quadratic.
	var pending []string
	pendingAt := make(map[string][]int)
	removed := make([]bool, 0, len(msgs))
	head := 0
	addPending := func(id string) {
		pendingAt[id] = append(pendingAt[id], len(pending))
		pending = append(pending, id)
		removed = append(removed, false)
	}
	takePending := func() (string, bool) {
		for head < len(pending) && removed[head] {
			head++
		}
		if head >= len(pending) {
			return "", false
		}
		id := pending[head]
		pendingAt[id] = pendingAt[id][1:]
		head++
		return id, true
	}
	dropPending := func(id string) {
		q := pendingAt[id]
		if len(q) == 0 {
			return
		}
		removed[q[0]] = true
		pendingAt[id] = q[1:]
	}
	toolSeq := 0
	for i, m := range msgs {
		msgMap, ok := m.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msgMap["role"].(string)
		switch role {
		case "assistant":
			if tcs, ok := msgMap["tool_calls"].([]any); ok && len(tcs) > 0 {
				for k, tcRaw := range tcs {
					if tcMap, ok := tcRaw.(map[string]any); ok {
						id, _ := tcMap["id"].(string)
						if id == "" {
							id = fmt.Sprintf("call_%d_%d", toolSeq, k)
							tcMap["id"] = id
						}
						addPending(id)
					}
				}
				toolSeq++
			}
		case "tool":
			id, _ := msgMap["tool_call_id"].(string)
			if id != "" {
				dropPending(id)
			} else {
				if pendingID, ok := takePending(); ok {
					msgMap["tool_call_id"] = pendingID
				} else {
					msgMap["tool_call_id"] = fmt.Sprintf("call_tool_%d", i)
				}
			}
		}
	}
}

// repairToolCallIDsInJSON repairs missing tool_call_id directly on raw JSON body if it contains messages.
func repairToolCallIDsInJSON(body []byte) []byte {
	var m map[string]any
	if err := json.UnmarshalNumbered(body, &m); err != nil {
		return body
	}
	if _, ok := m["messages"]; ok {
		repairToolCallIDsInMap(m)
		if out, err := json.Marshal(m); err == nil {
			return out
		}
	}
	return body
}
