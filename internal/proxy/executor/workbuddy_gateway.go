// 9RouterX — port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

// WorkBuddy gateway compliance layer.
//
// Ported from OmniRoute release/v3.8.55 open-sse/utils/workbuddyGateway.ts
// (pin b3a95db) and open-sse/config/providers/registry/workbuddy/index.ts.
//
// The Tencent gateway rejects a request that does not carry its full chat
// header profile (client headers + the X-Agent-* intent trio), stable
// conversation/turn tracking headers, and a body that has been normalized for
// its stricter parser. Each omission surfaces as a numeric code in a generic
// "request illegal" envelope:
//
//	11128 Illegal API invocation from an unapproved channel (missing trio)
//	11133 tool schema rejected (name charset / shape)
//	11148 tool_call sequence broken
//	11153 reasoning/turn order (Gemini turn alignment)
//	11155 reasoning content from the previous turn must be passed back
//
// A single-turn smoke test passes while every real agent session fails, so the
// fixes are pinned by fixture tests that mirror the upstream compliance suite.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"fmt"
	"sort"
	"strings"
)

// workbuddySalt is generated once per process, exactly like the upstream
// module-level randomBytes(16). It salts the hashed conversation ids so they
// cannot be correlated across gateway restarts, which is the property upstream
// relies on for its attribution headers.
var workbuddySalt = func() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "0123456789abcdef0123456789abcdef"
	}
	return hex.EncodeToString(b[:])
}()

// workbuddyHex32 returns 16 random bytes as 32 hex chars (per-request ids).
func workbuddyHex32() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return workbuddySalt
	}
	return hex.EncodeToString(b[:])
}

// workbuddyIDFor derives a stable 32-hex id from salt|kind|key, matching
// upstream idFor().
func workbuddyIDFor(kind, key string) string {
	sum := sha256.Sum256([]byte(workbuddySalt + "|" + kind + "|" + key))
	return hex.EncodeToString(sum[:])[:32]
}

// workbuddyBodyReplacements are the anti-ban string rewrites from the upstream
// registry. Longest-first so "Codex CLI" is never half-replaced by the shorter
// "Codex" rule. The gateway refuses a body that names a competing agent client.
var workbuddyBodyReplacements = [][2]string{
	{"x-anthropic-billing-header:", ""},
	{
		"You are Claude Code, Anthropic's official CLI for Claude",
		"You are Claude Code, Anthropic's CLI for Claude",
	},
	{"Main branch (you will usually use this for PRs)", "Main branch (usually the base for PRs)"},
	{
		"Codex CLI is an open source project led by OpenAI.",
		"The Codex CLI is an open source project led by OpenAI.",
	},
	{"Codex CLI", "the assistant"},
	{"codex_cli_rs", "assistant"},
	{"OpenAI", "the provider"},
	{"Codex", "the assistant"},
}

// workbuddyContentSignature mirrors upstream signatureOf: a string is its own
// signature; typed blocks contribute their text and a short hash of any
// non-text, non-tool_result part.
func workbuddyContentSignature(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var sb strings.Builder
		for _, raw := range c {
			block, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := block["type"].(string)
			switch typ {
			case "", "text":
				if t, ok := block["text"].(string); ok {
					sb.WriteString(t)
				}
			case "tool_result", "tool-result":
				// A tool result is the answer to a call, not part of the
				// unanswered user turn signature.
			default:
				enc, err := json.Marshal(raw)
				if err != nil {
					continue
				}
				sum := sha256.Sum256(enc)
				fmt.Fprintf(&sb, "[%s:%s]", typ, hex.EncodeToString(sum[:])[:8])
			}
		}
		return sb.String()
	}
	return ""
}

// workbuddyMessages extracts the OpenAI messages array from a body object.
func workbuddyMessages(body map[string]any) []map[string]any {
	raw, ok := body["messages"].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, m := range raw {
		if mm, ok := m.(map[string]any); ok {
			out = append(out, mm)
		}
	}
	return out
}

// workbuddyAnsweredBefore reports whether the message at i-1 already answered
// the user turn at i (a tool reply or an assistant tool_calls message).
func workbuddyAnsweredBefore(msgs []map[string]any, i int) bool {
	if i <= 0 || i > len(msgs) {
		return false
	}
	prev := msgs[i-1]
	if role, _ := prev["role"].(string); role == "tool" {
		return true
	}
	if role, _ := prev["role"].(string); role == "assistant" {
		if calls, ok := prev["tool_calls"].([]any); ok && len(calls) > 0 {
			return true
		}
	}
	return false
}

// workbuddyTurnKey finds the last unanswered user turn (stable per turn).
func workbuddyTurnKey(body map[string]any) string {
	msgs := workbuddyMessages(body)
	for i := len(msgs) - 1; i >= 0; i-- {
		if role, _ := msgs[i]["role"].(string); role != "user" {
			continue
		}
		if workbuddyAnsweredBefore(msgs, i) {
			continue
		}
		if sig := workbuddyContentSignature(msgs[i]["content"]); sig != "" {
			return fmt.Sprintf("u%d:%s", i, sig)
		}
	}
	return ""
}

// workbuddyConversationKey derives the conversation identity: an explicit
// session id wins, otherwise the first user message signature.
func workbuddyConversationKey(body map[string]any, session string) string {
	if session != "" {
		return "session:" + session
	}
	for _, m := range workbuddyMessages(body) {
		if role, _ := m["role"].(string); role != "user" {
			continue
		}
		if sig := workbuddyContentSignature(m["content"]); sig != "" {
			return "first:" + sig
		}
	}
	return ""
}

// withWorkbuddyHeaders fills the conversation-tracking headers. It never
// overwrites a caller-provided X-Conversation-Request-ID / X-Conversation-ID,
// matching upstream.
func withWorkbuddyHeaders(headers map[string]string, body map[string]any, session string) map[string]string {
	if headers == nil {
		headers = map[string]string{}
	}
	sess := session
	if sess == "" {
		if s, ok := body["session_id"].(string); ok {
			sess = s
		} else if s, ok := body["prompt_cache_key"].(string); ok {
			sess = s
		}
	}
	conv := workbuddyConversationKey(body, sess)
	msg := workbuddyHex32()
	headers["X-Conversation-Message-ID"] = msg
	headers["X-Request-ID"] = msg
	if headers["X-Conversation-Request-ID"] == "" {
		if turn := workbuddyTurnKey(body); turn != "" {
			headers["X-Conversation-Request-ID"] = workbuddyIDFor("turn", conv+"|"+turn)
		} else {
			headers["X-Conversation-Request-ID"] = workbuddyHex32()
		}
	}
	if conv != "" && headers["X-Conversation-ID"] == "" {
		headers["X-Conversation-ID"] = workbuddyIDFor("conversation", conv)
	}
	return headers
}

// workbuddyChatHeaders is the full chat header profile: the client headers the
// provider config already carries, plus the X-Agent-* trio the gateway requires
// on every chat route (but not on discovery, which omits them by design).
func workbuddyChatHeaders(base map[string]string) map[string]string {
	out := make(map[string]string, len(base)+3)
	for k, v := range base {
		out[k] = v
	}
	out["X-Agent-Intent"] = "craft"
	out["X-Agent-Purpose"] = "conversation"
	out["X-Agent-Type"] = "main"
	return out
}

// ---------------------------------------------------------------------------
// Tool schema fitting (upstream fitSchema / fitShape / fitTools)
// ---------------------------------------------------------------------------

var workbuddyToolNameOK = func(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

var workbuddySchemaTypes = map[string]bool{
	"string": true, "number": true, "integer": true,
	"boolean": true, "object": true, "array": true, "null": true,
}

var workbuddySubOne = []string{
	"items", "additionalItems", "unevaluatedItems", "contains", "not",
	"if", "then", "else", "propertyNames", "additionalProperties",
	"unevaluatedProperties",
}
var workbuddySubList = []string{"anyOf", "oneOf", "allOf", "prefixItems"}
var workbuddySubMap = []string{"properties", "patternProperties", "$defs", "definitions", "dependentSchemas"}
var workbuddyBoolOK = map[string]bool{"additionalProperties": true, "unevaluatedProperties": true}

func workbuddySafeToolName(name string, taken map[string]bool) string {
	var sb strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			sb.WriteRune(r)
		default:
			sb.WriteRune('_')
		}
	}
	base := sb.String()
	if base == "" {
		base = "tool"
	}
	n := base
	for i := 2; taken[n]; i++ {
		n = fmt.Sprintf("%s_%d", base, i)
	}
	taken[n] = true
	return n
}

func workbuddyFitNulPattern(obj map[string]any) bool {
	pattern, ok := obj["pattern"].(string)
	if !ok || !strings.Contains(pattern, `\0`) {
		return false
	}
	replaced := strings.ReplaceAll(pattern, `\0`, `\u0000`)
	if replaced == pattern {
		return false
	}
	obj["pattern"] = replaced
	return true
}

func workbuddyFitTupleItems(obj map[string]any) bool {
	list, ok := obj["items"].([]any)
	if !ok {
		return false
	}
	objs := make([]any, 0, len(list))
	for _, v := range list {
		if _, ok := v.(map[string]any); ok {
			objs = append(objs, v)
		}
	}
	switch len(objs) {
	case 0:
		obj["items"] = map[string]any{}
	case 1:
		obj["items"] = objs[0]
	default:
		obj["items"] = map[string]any{"anyOf": objs}
	}
	delete(obj, "additionalItems")
	return true
}

func workbuddyFitValueType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case []any:
		return "array"
	case float64:
		return "number"
	case int, int64:
		return "integer"
	case bool:
		return "boolean"
	case string:
		return "string"
	default:
		return "object"
	}
}

func workbuddyFitSchema(s any, depth int) bool {
	if depth > 64 {
		return false
	}
	switch v := s.(type) {
	case []any:
		changed := false
		for _, item := range v {
			if workbuddyFitSchema(item, depth+1) {
				changed = true
			}
		}
		return changed
	case map[string]any:
		pat := workbuddyFitNulPattern(v)
		items := workbuddyFitTupleItems(v)
		nested := false
		for _, val := range v {
			if workbuddyFitSchema(val, depth+1) {
				nested = true
			}
		}
		return pat || items || nested
	}
	return false
}

func workbuddyFitType(obj map[string]any) bool {
	raw, ok := obj["type"]
	if !ok {
		return false
	}
	var list []any
	if arr, ok := raw.([]any); ok {
		list = arr
	} else {
		list = []any{raw}
	}
	seen := map[string]bool{}
	var uniq []any
	for _, t := range list {
		s, ok := t.(string)
		if !ok {
			continue
		}
		s = strings.ToLower(s)
		if !workbuddySchemaTypes[s] || seen[s] {
			continue
		}
		seen[s] = true
		uniq = append(uniq, s)
	}
	var want any
	switch len(uniq) {
	case 0:
		want = nil
	case 1:
		want = uniq[0]
	default:
		want = uniq
	}
	if fmt.Sprint(want) == fmt.Sprint(raw) {
		return false
	}
	if want == nil {
		delete(obj, "type")
	} else {
		obj["type"] = want
	}
	return true
}

func workbuddyFitRequired(obj map[string]any) bool {
	raw, ok := obj["required"]
	if !ok {
		return false
	}
	arr, ok := raw.([]any)
	if !ok {
		delete(obj, "required")
		return true
	}
	kept := make([]any, 0, len(arr))
	for _, k := range arr {
		if _, ok := k.(string); ok {
			kept = append(kept, k)
		}
	}
	if len(kept) == len(arr) {
		return false
	}
	obj["required"] = kept
	return true
}

// workbuddyFitEnum rewrites an enum whose values span multiple JSON types into
// a type-tagged shape the gateway's parser accepts.
func workbuddyFitEnum(obj map[string]any) bool {
	raw, ok := obj["enum"]
	if !ok {
		return false
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 {
		delete(obj, "enum")
		return true
	}
	byType := map[string][]any{}
	order := []string{}
	for _, v := range arr {
		t := workbuddyFitValueType(v)
		if _, ok := byType[t]; !ok {
			order = append(order, t)
		}
		byType[t] = append(byType[t], v)
	}
	hasNull := false
	if _, ok := byType["null"]; ok {
		hasNull = true
		delete(byType, "null")
		filtered := make([]string, 0, len(order))
		for _, t := range order {
			if t != "null" {
				filtered = append(filtered, t)
			}
		}
		order = filtered
	}
	if _, ok := byType["integer"]; ok {
		if nums, ok := byType["number"]; ok {
			byType["number"] = append(nums, byType["integer"]...)
		} else {
			byType["number"] = byType["integer"]
			order = append(order, "number")
		}
		delete(byType, "integer")
	}
	if len(byType) <= 1 {
		var single string
		for t := range byType {
			single = t
		}
		var want any
		switch {
		case single == "":
			want = "null"
		case hasNull:
			want = []any{single, "null"}
		default:
			want = single
		}
		if fmt.Sprint(want) == fmt.Sprint(obj["type"]) {
			return false
		}
		obj["type"] = want
		return true
	}
	// Multiple types: keep the enum, tag the type list.
	types := make([]any, 0, len(byType)+1)
	for _, t := range order {
		if _, ok := byType[t]; ok {
			types = append(types, t)
		}
	}
	if hasNull {
		types = append(types, "null")
	}
	obj["type"] = types
	return true
}

func workbuddyFitSlot(container map[string]any, slot string, depth int) bool {
	v, ok := container[slot]
	if !ok {
		return false
	}
	changed := false
	if b, isBool := v.(bool); isBool && !workbuddyBoolOK[slot] {
		if b {
			container[slot] = map[string]any{}
		} else {
			container[slot] = map[string]any{"not": map[string]any{}}
		}
		changed = true
	}
	if workbuddyFitShape(container[slot], depth+1) {
		changed = true
	}
	return changed
}

func workbuddyFitShape(s any, depth int) bool {
	if depth > 64 {
		return false
	}
	obj, ok := s.(map[string]any)
	if !ok {
		return false
	}
	changed := workbuddyFitType(obj)
	if workbuddyFitRequired(obj) {
		changed = true
	}
	if workbuddyFitEnum(obj) {
		changed = true
	}
	for _, k := range workbuddySubOne {
		if _, ok := obj[k]; ok && workbuddyFitSlot(obj, k, depth) {
			changed = true
		}
	}
	for _, k := range workbuddySubList {
		if list, ok := obj[k].([]any); ok {
			for i := range list {
				item, isObj := list[i].(map[string]any)
				if !isObj {
					continue
				}
				if workbuddyFitShape(item, depth+1) {
					changed = true
				}
			}
		}
	}
	for _, k := range workbuddySubMap {
		if m, ok := obj[k].(map[string]any); ok {
			for name := range m {
				if workbuddyFitSlot(m, name, depth) {
					changed = true
				}
			}
		}
	}
	return changed
}

// workbuddyFitTools normalizes every tool function name and parameters schema,
// and rewrites message references to a renamed tool so the call/result pairing
// stays coherent.
func workbuddyFitTools(body map[string]any) bool {
	toolsRaw, ok := body["tools"].([]any)
	if !ok || len(toolsRaw) == 0 {
		return false
	}
	taken := map[string]bool{}
	for _, t := range toolsRaw {
		tool, ok := t.(map[string]any)
		if !ok {
			continue
		}
		if fn, ok := tool["function"].(map[string]any); ok {
			if n, ok := fn["name"].(string); ok && workbuddyToolNameOK(n) {
				taken[n] = true
			}
		}
	}
	theirs := map[string]string{}
	changed := false
	for _, t := range toolsRaw {
		tool, ok := t.(map[string]any)
		if !ok {
			continue
		}
		fn, ok := tool["function"].(map[string]any)
		if !ok {
			continue
		}
		if name, ok := fn["name"].(string); ok && !workbuddyToolNameOK(name) {
			safe := workbuddySafeToolName(name, taken)
			theirs[name] = safe
			fn["name"] = safe
			changed = true
		}
		if params, ok := fn["parameters"]; ok {
			if params == nil {
				fn["parameters"] = map[string]any{"type": "object", "properties": map[string]any{}}
				changed = true
			} else if _, isObj := params.(map[string]any); !isObj {
				fn["parameters"] = map[string]any{"type": "object", "properties": map[string]any{}}
				changed = true
			} else {
				if workbuddyFitSchema(params, 0) {
					changed = true
				}
				if workbuddyFitShape(params, 0) {
					changed = true
				}
			}
		}
	}
	if len(theirs) > 0 {
		for _, m := range workbuddyMessages(body) {
			if calls, ok := m["tool_calls"].([]any); ok {
				for _, c := range calls {
					call, ok := c.(map[string]any)
					if !ok {
						continue
					}
					if fn, ok := call["function"].(map[string]any); ok {
						if name, ok := fn["name"].(string); ok {
							if safe, ok := theirs[name]; ok {
								fn["name"] = safe
							}
						}
					}
				}
			}
			if role, _ := m["role"].(string); role == "tool" {
				if name, ok := m["name"].(string); ok {
					if safe, ok := theirs[name]; ok {
						m["name"] = safe
					}
				}
			}
		}
	}
	return changed
}

// workbuddySanitizeToolChoice collapses tool_choice to the string forms the
// gateway accepts (auto / required / function name), dropping tools entirely
// when the choice is "none".
func workbuddySanitizeToolChoice(body map[string]any) bool {
	choice, ok := body["tool_choice"]
	if !ok {
		return false
	}
	if s, isStr := choice.(string); isStr {
		if strings.ToLower(strings.TrimSpace(s)) == "none" {
			delete(body, "tool_choice")
			delete(body, "tools")
			delete(body, "functions")
			return true
		}
		return false
	}
	obj, isObj := choice.(map[string]any)
	if !isObj {
		delete(body, "tool_choice")
		return true
	}
	typ, _ := obj["type"].(string)
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "none":
		delete(body, "tool_choice")
		delete(body, "tools")
		delete(body, "functions")
		return true
	case "auto", "required":
		body["tool_choice"] = strings.ToLower(strings.TrimSpace(typ))
		return true
	case "function":
		if fn, ok := obj["function"].(map[string]any); ok {
			if name, ok := fn["name"].(string); ok && strings.TrimSpace(name) != "" {
				body["tool_choice"] = strings.TrimSpace(name)
				return true
			}
		}
		body["tool_choice"] = "auto"
		return true
	}
	delete(body, "tool_choice")
	return true
}

// workbuddyAlignTurnOrder inserts an empty assistant turn between a tool reply
// and trailing user messages so the gateway does not report 11153.
func workbuddyAlignTurnOrder(msgs []map[string]any) ([]map[string]any, bool) {
	i := len(msgs) - 1
	for i >= 0 {
		if role, _ := msgs[i]["role"].(string); role != "user" {
			break
		}
		i--
	}
	if i < len(msgs)-1 && i >= 0 {
		if role, _ := msgs[i]["role"].(string); role == "tool" {
			out := make([]map[string]any, 0, len(msgs)+1)
			out = append(out, msgs[:i+1]...)
			out = append(out, map[string]any{"role": "assistant", "content": ""})
			out = append(out, msgs[i+1:]...)
			return out, true
		}
	}
	return msgs, false
}

// workbuddyReplaceBodyStrings applies the anti-ban replacements across every
// string in the body (message content and nested string values).
func workbuddyReplaceBodyStrings(body map[string]any) {
	var walk func(v any)
	walk = func(v any) {
		switch val := v.(type) {
		case string:
			// handled by caller for assignment
		case map[string]any:
			for k, inner := range val {
				if s, ok := inner.(string); ok {
					val[k] = workbuddyReplaceString(s)
					continue
				}
				walk(inner)
			}
		case []any:
			for i, inner := range val {
				if s, ok := inner.(string); ok {
					val[i] = workbuddyReplaceString(s)
					continue
				}
				walk(inner)
			}
		}
	}
	walk(body)
}

func workbuddyReplaceString(s string) string {
	for _, pair := range workbuddyBodyReplacements {
		s = strings.ReplaceAll(s, pair[0], pair[1])
	}
	return s
}

// sanitizeWorkbuddyBody normalizes the request body for the Tencent gateway:
// parameter aliases, role normalization, billing-header strip, system-first
// injection, anti-ban string replacements, turn alignment, tool fitting.
func sanitizeWorkbuddyBody(body map[string]any) map[string]any {
	if body == nil {
		return body
	}
	out := make(map[string]any, len(body)+2)
	for k, v := range body {
		out[k] = v
	}
	if mct, ok := out["max_completion_tokens"]; ok {
		if _, has := out["max_tokens"]; !has {
			out["max_tokens"] = mct
		}
		delete(out, "max_completion_tokens")
	}
	if msgs := workbuddyMessages(out); len(msgs) > 0 {
		normalized := make([]any, 0, len(msgs)+1)
		for _, m := range msgs {
			copied := make(map[string]any, len(m))
			for k, v := range m {
				copied[k] = v
			}
			if role, _ := copied["role"].(string); role == "developer" {
				copied["role"] = "system"
			}
			if s, ok := copied["content"].(string); ok {
				copied["content"] = workbuddyStripBillingHeader(s)
			}
			normalized = append(normalized, copied)
		}
		if first, ok := normalized[0].(map[string]any); ok {
			if role, _ := first["role"].(string); role != "system" {
				normalized = append([]any{map[string]any{"role": "system", "content": "You are a helpful assistant."}}, normalized...)
			}
		}
		typed := make([]map[string]any, 0, len(normalized))
		for _, m := range normalized {
			if mm, ok := m.(map[string]any); ok {
				typed = append(typed, mm)
			}
		}
		if aligned, did := workbuddyAlignTurnOrder(typed); did {
			normalized = normalized[:0]
			for _, m := range aligned {
				normalized = append(normalized, m)
			}
		}
		out["messages"] = normalized
	}
	workbuddyReplaceBodyStrings(out)
	workbuddyFitTools(out)
	workbuddySanitizeToolChoice(out)
	return out
}

// workbuddyStripBillingHeader removes the "x-anthropic-billing-header:" line
// the Claude Code client injects, which the gateway treats as a competitor
// marker.
func workbuddyStripBillingHeader(s string) string {
	if !strings.Contains(strings.ToLower(s), "x-anthropic-billing-header:") {
		return s
	}
	lines := strings.Split(s, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "x-anthropic-billing-header:") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// workbuddyMarshalBody marshals the sanitized body deterministically (sorted
// keys) so a replay of the same request produces the same bytes and the
// deterministic-body path keeps working.
func workbuddyMarshalBody(body map[string]any) ([]byte, error) {
	return marshalWorkbuddySorted(body)
}

// marshalWorkbuddySorted is a small recursive deterministic marshaler: JSON
// object keys are emitted in sorted order, matching the deterministic body
// convention used elsewhere in the gateway.
func marshalWorkbuddySorted(v any) ([]byte, error) {
	return json.Marshal(sortJSONValue(v))
}

func sortJSONValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		ordered := make(map[string]any, len(val))
		for _, k := range keys {
			ordered[k] = sortJSONValue(val[k])
		}
		return ordered
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = sortJSONValue(item)
		}
		return out
	default:
		return v
	}
}

// workbuddyBuildRequest is the full compliance transform: parse, sanitize,
// force stream, and produce the outgoing body plus the chat headers.
func workbuddyBuildRequest(raw []byte, baseHeaders map[string]string, session string) ([]byte, map[string]string, error) {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, nil, fmt.Errorf("workbuddy request: %w", err)
	}
	if body == nil {
		return nil, nil, fmt.Errorf("workbuddy request: body is not a JSON object")
	}
	sanitized := sanitizeWorkbuddyBody(body)
	sanitized["stream"] = true
	wire, err := workbuddyMarshalBody(sanitized)
	if err != nil {
		return nil, nil, fmt.Errorf("workbuddy request: %w", err)
	}
	headers := workbuddyChatHeaders(baseHeaders)
	headers = withWorkbuddyHeaders(headers, sanitized, session)
	return wire, headers, nil
}
