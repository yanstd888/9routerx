// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package providers

import "strings"

// FilterSubqChatModels keeps the /v1/models rows the chat lane can route.
// SubQ's catalogue also lists the Snap decision model (subq-snap-*), which
// only answers on POST /v1/systemone; without this filter "Check Latest
// Models" would offer it as a chat seat and every request to it would fail.
func FilterSubqChatModels(items []any) []any {
	out := make([]any, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := m["id"].(string)
		if id == "" || seen[id] || strings.HasPrefix(id, "subq-snap") {
			continue
		}
		seen[id] = true
		out = append(out, m)
	}
	return out
}
