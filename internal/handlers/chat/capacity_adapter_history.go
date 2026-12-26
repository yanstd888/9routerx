// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	json "github.com/yanstd888/9routerx/internal/fastjson"

	"github.com/yanstd888/9routerx/internal/providers"
)

// A capacity-adapter model is only reached because the request's original model
// could not serve it, and the pool often holds a model with a far smaller
// context window than the one the client was sending to. Sending the full
// history to it fails upstream on length.
//
// stripHistoryForContext trims the conversation to fit by dropping the OLDEST
// turns. It preserves every system/instruction message and the trailing user
// run carrying the media the switch happened for (the tail), and it returns the
// body untouched when the whole conversation already fits.
//
// Port of upstream stripHistoryForContext (open-sse/services/capacityAdapter.js).

// charsPerToken is a rough estimate; pulling in a tokenizer dependency for one
// budget check is not worth it. Upstream uses the same constant.
const charsPerToken = 4

// historyBudgetFraction leaves room inside the window for the response.
const historyBudgetFraction = 0.8

// stripHistoryForContext returns the request body trimmed to fit contextWindow.
// The input is returned untouched when nothing needs dropping.
func stripHistoryForContext(body []byte, contextWindow int) []byte {
	var req map[string]any
	if err := json.UnmarshalNumbered(body, &req); err != nil {
		return body
	}

	key, arr, ok := historyArray(req)
	if !ok || len(arr) == 0 {
		return body
	}

	systemMsgs, rest := splitSystemMessages(arr)
	if len(rest) == 0 {
		return body
	}

	tail := historyTail(key, rest)
	older := rest[:len(rest)-len(tail)]
	if len(older) == 0 {
		return body
	}

	// 80% of the adapter model's window, in characters.
	window := contextWindow
	if window <= 0 {
		window = 200000
	}
	budget := int(float64(window) * historyBudgetFraction * charsPerToken)

	// The whole conversation fits: leave the body byte-for-byte alone. Trimming
	// to a fixed head count here would drop recent turns for no reason.
	total := contentLen(systemMsgs) + contentLen(older) + contentLen(tail)
	if total <= budget {
		return body
	}

	// Drop the OLDEST turns first: the newest history sits next to the current
	// turn and is what the model needs to answer it.
	cut := 0
	for total > budget && cut < len(older) {
		total -= blockLen(historyItemContent(older[cut]))
		cut++
	}

	trimmed := make([]any, 0, len(systemMsgs)+len(older)-cut+len(tail))
	trimmed = append(trimmed, systemMsgs...)
	trimmed = append(trimmed, older[cut:]...)
	trimmed = append(trimmed, tail...)
	req[key] = trimmed

	out, err := json.Marshal(req)
	if err != nil {
		return body
	}
	return out
}

// historyArray finds the conversation array in a request body and returns the
// key holding it plus its contents.
func historyArray(req map[string]any) (string, []any, bool) {
	for _, key := range []string{"messages", "input", "contents"} {
		if arr, ok := req[key].([]any); ok {
			return key, arr, true
		}
	}
	return "", nil, false
}

// historyTail returns the trailing run of the current turn. messages/contents
// use the role walk; the Responses input[] lane also treats a model tool call as
// a turn boundary, because those items carry no role.
func historyTail(key string, rest []any) []any {
	if key != "input" {
		return trailingUserItems(rest)
	}
	i := len(rest) - 1
	for i >= 0 {
		if isResponsesModelItem(rest[i]) {
			break
		}
		i--
	}
	return rest[i+1:]
}

// isResponsesModelItem reports whether a Responses input[] item was produced by
// the model: a message with an assistant role, or a tool call.
func isResponsesModelItem(item any) bool {
	m, ok := item.(map[string]any)
	if !ok {
		return false
	}
	if isAssistantRole(stringOf(m, "role")) {
		return true
	}
	return stringOf(m, "type") == "function_call"
}

// splitSystemMessages partitions a conversation into system/instruction
// messages and everything else, preserving relative order in both.
func splitSystemMessages(arr []any) (system, rest []any) {
	for _, item := range arr {
		role := ""
		if m, ok := item.(map[string]any); ok {
			role = stringOf(m, "role")
		}
		if role == "system" || role == "developer" {
			system = append(system, item)
		} else {
			rest = append(rest, item)
		}
	}
	return system, rest
}

// contentLen sums the estimated length of a set of messages.
func contentLen(items []any) int {
	total := 0
	for _, it := range items {
		total += blockLen(historyItemContent(it))
	}
	return total
}

// blockLen estimates a message or block's length in characters.
func blockLen(content any) int {
	switch v := content.(type) {
	case string:
		return len(v)
	case []any:
		total := 0
		for _, b := range v {
			bm, ok := b.(map[string]any)
			if !ok {
				total += 50
				continue
			}
			if s := stringOf(bm, "text"); s != "" {
				total += len(s)
				continue
			}
			total += 50
		}
		return total
	default:
		return 0
	}
}

// itemContent returns a message's text carrier: the OpenAI/Claude content
// field, falling back to the Gemini parts field.
func itemContent(item any) any {
	m, ok := item.(map[string]any)
	if !ok {
		return nil
	}
	if c, ok := m["content"]; ok {
		return c
	}
	return m["parts"]
}

// historyItemContent is itemContent plus the Responses tool-item carriers: a
// function call keeps its payload in arguments, its result in output.
func historyItemContent(item any) any {
	if content := itemContent(item); content != nil {
		return content
	}
	m, ok := item.(map[string]any)
	if !ok {
		return nil
	}
	if output, ok := m["output"]; ok {
		return output
	}
	return m["arguments"]
}

// adapterTrimmedBody returns the request body for a combo entry, trimmed when
// that entry is a capacity-adapter model with a smaller context window.
func adapterTrimmedBody(body []byte, entry string, adapterModels []string) []byte {
	if !slices.Contains(adapterModels, entry) {
		return body
	}
	return stripHistoryForContext(body, adapterContextWindow(entry))
}

// adapterTrimmedMap is adapterTrimmedBody for an already-decoded body.
func adapterTrimmedMap(req map[string]any, entry string, adapterModels []string) (map[string]any, error) {
	if !slices.Contains(adapterModels, entry) {
		out := make(map[string]any, len(req))
		maps.Copy(out, req)
		return out, nil
	}

	encoded, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request body: %w", err)
	}
	trimmed := stripHistoryForContext(encoded, adapterContextWindow(entry))

	var out map[string]any
	if err := json.UnmarshalNumbered(trimmed, &out); err != nil {
		return nil, fmt.Errorf("unmarshal trimmed request body: %w", err)
	}
	return out, nil
}

// adapterContextWindow returns the declared context window of an adapter model,
// or 0 when the catalog does not declare one.
func adapterContextWindow(modelEntry string) int {
	provider, model, _ := strings.Cut(modelEntry, "/")
	if model == "" {
		model = provider
	}
	caps := providers.GetCapabilitiesForModel(provider, model)
	if caps.ContextWindow > 0 {
		return caps.ContextWindow
	}
	window, _ := providers.GetModelTokenLimits(model)
	return window
}
