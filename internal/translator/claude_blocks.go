// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package translator

import "strings"

// Block types the Claude Messages API accepts in a message content array.
const (
	claudeBlockText       = "text"
	claudeBlockThinking   = "thinking"
	claudeBlockToolResult = "tool_result"
	// ContainerUpload references a file uploaded through the Anthropic Files
	// API (upstream #4316); it carries a file_id instead of inline bytes.
	claudeBlockContainerUpload = "container_upload"
)

// knownEmptyBlock reports a block that carries nothing Anthropic will accept.
// The rule is a denylist: only shapes the gateway can prove empty are dropped.
// Anything else — container_upload, an inline-tools block, a type this release
// has never seen — is content, because silently deleting it hides the failure
// from both the caller and the log (design D1/D2).
//
// Text is empty when blank: Anthropic 400s on empty text, and a whitespace-only
// turn carries nothing either.
// Thinking is empty unless it carries a valid Claude signature, so unsigned
// thinking is dropped while valid blank thinking survives.
// A tool_result answers an assistant tool_use, so it keeps its turn alive
// whatever it carries: dropping it would leave the tool_use unanswered and the
// API rejects that pairing. A tool_use is never empty either, whatever its
// input holds.
func knownEmptyBlock(block map[string]any) bool {
	bType, _ := block["type"].(string)
	switch bType {
	case claudeBlockText:
		text, _ := block["text"].(string)
		return strings.TrimSpace(text) == ""
	case claudeBlockThinking:
		sig, _ := block["signature"].(string)
		return !IsValidClaudeSignature(sig)
	}
	return false
}

// isContentfulBlock reports whether one content block keeps its message alive.
func isContentfulBlock(block map[string]any) bool { return !knownEmptyBlock(block) }

// isContentfulContent reports whether a message's `content` holds anything
// worth forwarding. Both wire shapes count: a bare string and a single content
// block object sent in place of the array.
func isContentfulContent(content any) bool {
	switch c := content.(type) {
	case string:
		return strings.TrimSpace(c) != ""
	case []any:
		for _, bRaw := range c {
			if block, ok := bRaw.(map[string]any); ok && isContentfulBlock(block) {
				return true
			}
		}
	case map[string]any:
		return isContentfulBlock(c)
	}
	return false
}

// markLastCacheableBlock puts a 5-minute ephemeral breakpoint on the last
// cache-eligible block of a message and reports whether one was found.
// thinking/redacted_thinking blocks do not accept cache_control.
func markLastCacheableBlock(content []any) bool {
	for i := len(content) - 1; i >= 0; i-- {
		block, ok := content[i].(map[string]any)
		if !ok {
			continue
		}
		if bType, _ := block["type"].(string); bType == claudeBlockThinking || bType == "redacted_thinking" {
			continue
		}
		block["cache_control"] = map[string]any{"type": "ephemeral"}
		return true
	}
	return false
}

// markFinalToolResults caches the tool loop's final tool results.
//
// A tool loop's request ends with the results of the last assistant turn's
// tool calls — after that turn's breakpoint — so they are billed as uncached
// input and only written to the cache by the *next* request, which appends to
// them. While the 4-marker budget has room, a 5m breakpoint on that final user
// turn caches them now and the next step reads them. A turn that already holds a
// marker is left alone, so re-anchoring stays idempotent.
func markFinalToolResults(req map[string]any) bool {
	messages, ok := req["messages"].([]any)
	if !ok || len(messages) == 0 {
		return false
	}
	last, ok := messages[len(messages)-1].(map[string]any)
	if !ok {
		return false
	}
	if role, _ := last["role"].(string); role != "user" {
		return false
	}
	content, ok := last["content"].([]any)
	if !ok {
		return false
	}
	hasResult, hasMarker := false, false
	for _, bRaw := range content {
		block, ok := bRaw.(map[string]any)
		if !ok {
			continue
		}
		if bType, _ := block["type"].(string); bType == claudeBlockToolResult {
			hasResult = true
		}
		if block["cache_control"] != nil {
			hasMarker = true
		}
	}
	if !hasResult || hasMarker {
		return false
	}
	if countCacheControlBlocks(req) >= cacheControlMarkerBudget {
		return false
	}
	return markLastCacheableBlock(content)
}
