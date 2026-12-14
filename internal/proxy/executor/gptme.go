// 9RouterX — derived from xrouter's gptme executor (upstream reverse-engineered
// from gpt.me/assets/chat). Port and modifications by the maintainers.
package executor

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	json "encoding/json/v2"

	"9routerx/proxy/internal/handlerutil"
	"9routerx/proxy/internal/proxy"
	"9routerx/proxy/internal/translator"
)

// GPT.me keyless free lane (xrouter A1). The endpoint answers anonymously:
// POST {model, role, messages} returns an OpenAI-style SSE stream. No key.
const (
	gptmeURL          = "https://gpt.me/api/chat"
	gptmeDefaultModel = "gpt-6-luna"
	gptmeLockedModel  = "gpt-6-sol"
	gptmeBrowserUA    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36"

	// gpt.me core.js ROLE_CHARS=2000. The server rejects longer roles with
	// 400 too_long (verified 2026-12-12).
	gptmeRoleChars = 2000
)

// gptmeKnownModels is the set of upstream ids, and gptmeModelAliases the
// spellings clients type; both mirror xrouter's resolver tables.
var gptmeKnownModels = map[string]bool{
	"gpt-6-luna": true, "gpt-6-1-terra": true, "gpt-6-sol": true,
}

var gptmeModelAliases = map[string]string{
	"luna": "gpt-6-luna", "gpt-6": "gpt-6-luna", "gpt-6.0": "gpt-6-luna",
	"terra": "gpt-6-1-terra", "gpt-6.1": "gpt-6-1-terra", "gpt-6.1-terra": "gpt-6-1-terra", "gpt-6-terra": "gpt-6-1-terra",
	"sol": "gpt-6-sol", "gpt-6.1-sol": "gpt-6-sol",
}

// errGptmeModelLocked marks the subscription-locked model, so the handler can
// answer the 403 the upstream client expects instead of a generic 400.
var errGptmeModelLocked = errors.New("gptme: model is subscription-locked upstream")

// resolveGptmeModel normalizes a requested id like xrouter's resolveGptMeModel:
// any provider prefix is stripped, the name is lowercased with whitespace and
// underscores folded to "-", known ids win, aliases map, and an unknown id falls
// back to the default model. The locked model is refused before dispatch.
func resolveGptmeModel(raw string) (string, error) {
	id := strings.ToLower(strings.TrimSpace(raw))
	if id == "" {
		return gptmeDefaultModel, nil
	}
	if i := strings.Index(id, "/"); i >= 0 {
		id = id[i+1:]
	}
	id = strings.Join(strings.FieldsFunc(id, func(r rune) bool {
		return r == ' ' || r == '	' || r == '_'
	}), "-")
	if !gptmeKnownModels[id] {
		mapped, ok := gptmeModelAliases[id]
		if !ok {
			mapped = gptmeDefaultModel
		}
		id = mapped
	}
	if id == gptmeLockedModel {
		return "", fmt.Errorf("%w: %s; choose %s or another free model", errGptmeModelLocked, gptmeLockedModel, gptmeDefaultModel)
	}
	return id, nil
}

// gptmeMessage is one upstream turn. role is the OpenAI role; content is text
// or a parts array for images.
type gptmeMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// buildGptmePayload converts the OpenAI request into gpt.me's body the way
// xrouter's buildGptMePayload does: system/developer text becomes the top-level
// `role` (the server prepends its own product prompt above it), and `messages`
// is one chronological pass where assistant tool calls and tool results become
// readable transcript lines IN PLACE (appending them at the end would reorder a
// multi-round agent loop).
func buildGptmePayload(model string, messages []translator.OpenAIMessage) map[string]any {
	var system []string
	turns := make([]gptmeMessage, 0, len(messages))
	for _, m := range messages {
		text := gptmeTextOf(m.Content)
		switch m.Role {
		case "system", "developer":
			if strings.TrimSpace(text) != "" {
				system = append(system, text)
			}
		case "user":
			parts := gptmeImageParts(m.Content)
			if len(parts) > 0 {
				if strings.TrimSpace(text) != "" {
					parts = append(parts, map[string]any{"type": "text", "text": text})
				}
				turns = append(turns, gptmeMessage{Role: "user", Content: parts})
			} else {
				turns = append(turns, gptmeMessage{Role: "user", Content: text})
			}
		case "assistant":
			if len(m.ToolCalls) > 0 {
				lines := make([]string, 0, len(m.ToolCalls)+1)
				if strings.TrimSpace(text) != "" {
					lines = append(lines, text)
				}
				for _, c := range m.ToolCalls {
					args := c.Function.Arguments
					if strings.TrimSpace(args) == "" {
						args = "{}"
					}
					lines = append(lines, fmt.Sprintf("[tool call %s] %s(%s)", c.ID, c.Function.Name, args))
				}
				turns = append(turns, gptmeMessage{Role: "assistant", Content: strings.Join(lines, "\n")})
			} else if strings.TrimSpace(text) != "" {
				turns = append(turns, gptmeMessage{Role: "assistant", Content: text})
			}
		case "tool", "function":
			head := "Tool result"
			if m.ToolCallID != "" {
				head += " (call " + m.ToolCallID + ")"
			}
			turns = append(turns, gptmeMessage{Role: "user", Content: head + ":\n" + text})
		}
	}
	merged := mergeGptmeTurns(turns)
	if len(merged) == 0 {
		merged = []gptmeMessage{{Role: "user", Content: "hi"}}
	}
	return map[string]any{
		"model":    model,
		"role":     capGptmeRole(strings.TrimSpace(strings.Join(system, "\n\n"))),
		"messages": merged,
	}
}

// capGptmeRole counts runes to keep UTF-8 intact. The browser counts UTF-16
// code units, so only astral characters such as emoji count differently.
func capGptmeRole(role string) string {
	if len(role) <= gptmeRoleChars {
		return role
	}
	runes := 0
	for i := range role {
		if runes == gptmeRoleChars {
			return role[:i]
		}
		runes++
	}
	return role
}

// gptmeTextOf is xrouter's textOf: a string as-is, or the text parts of a
// content array joined with newlines.
func gptmeTextOf(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		texts := make([]string, 0, len(v))
		for _, part := range v {
			if m, ok := part.(map[string]any); ok {
				if text, ok := m["text"].(string); ok && text != "" {
					texts = append(texts, text)
				}
			}
		}
		return strings.Join(texts, "\n")
	}
	return ""
}

// gptmeImageParts keeps only image_url parts, as xrouter's imageParts does.
func gptmeImageParts(content any) []any {
	arr, ok := content.([]any)
	if !ok {
		return nil
	}
	var out []any
	for _, part := range arr {
		if m, ok := part.(map[string]any); ok && m["type"] == "image_url" {
			out = append(out, map[string]any{"type": "image_url", "image_url": m["image_url"]})
		}
	}
	return out
}

// mergeGptmeTurns collapses consecutive same-role turns (the web backend wants
// clean alternation): two text turns join with a blank line, anything
// image-bearing becomes a parts array. Empty turns are dropped and the
// transcript must open with the user.
func mergeGptmeTurns(turns []gptmeMessage) []gptmeMessage {
	out := make([]gptmeMessage, 0, len(turns))
	for _, turn := range turns {
		empty := false
		switch v := turn.Content.(type) {
		case string:
			empty = strings.TrimSpace(v) == ""
		case []any:
			empty = len(v) == 0
		default:
			empty = turn.Content == nil
		}
		if empty {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Role == turn.Role {
			prevText, prevIsText := out[n-1].Content.(string)
			text, isText := turn.Content.(string)
			if prevIsText && isText {
				out[n-1].Content = prevText + "\n\n" + text
			} else {
				out[n-1].Content = append(gptmeToParts(out[n-1].Content), gptmeToParts(turn.Content)...)
			}
			continue
		}
		out = append(out, gptmeMessage{Role: turn.Role, Content: turn.Content})
	}
	for len(out) > 0 && out[0].Role != "user" {
		out = out[1:]
	}
	return out
}

// gptmeToParts renders a content value as a parts array for merging.
func gptmeToParts(content any) []any {
	switch v := content.(type) {
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return []any{map[string]any{"type": "text", "text": v}}
	case []any:
		return v
	}
	return nil
}

// mergeGptmeContent joins two content values: strings concatenate, and a parts
// array absorbs the other side as an extra text part so images are never lost.
func mergeGptmeContent(a, b any) any {
	as, aIsStr := a.(string)
	bs, bIsStr := b.(string)
	if aIsStr && bIsStr {
		return as + "\n" + bs
	}
	var parts []any
	appendParts := func(v any) {
		if s, ok := v.(string); ok {
			parts = append(parts, map[string]any{"type": "text", "text": s})
			return
		}
		if arr, ok := v.([]any); ok {
			parts = append(parts, arr...)
		}
	}
	appendParts(a)
	appendParts(b)
	return parts
}

// ForwardGptme handles chat completions for the GPT.me keyless lane.
func ForwardGptme(w http.ResponseWriter, req *Request) error {
	var parsed struct {
		Model    string                     `json:"model"`
		Messages []translator.OpenAIMessage `json:"messages"`
		Stream   bool                       `json:"stream"`
	}
	if err := json.Unmarshal(req.Body, &parsed); err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadRequest, "gptme: invalid request body")
		return err
	}
	model, err := resolveGptmeModel(parsed.Model)
	if err != nil {
		// A locked model is a refusal, not a malformed request: answer the
		// same 403 model_locked the upstream client returns.
		if errors.Is(err, errGptmeModelLocked) {
			handlerutil.WriteJSON(w, http.StatusForbidden, map[string]any{
				"error": map[string]string{"code": "model_locked", "message": err.Error()},
			})
			return err
		}
		handlerutil.WriteJSONError(w, http.StatusBadRequest, err.Error())
		return err
	}

	payloadBytes, err := json.Marshal(buildGptmePayload(model, parsed.Messages), json.Deterministic(true))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, "gptme: marshal error")
		return err
	}

	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	endpoint := gptmeURL
	if req.Config != nil && strings.TrimSpace(req.Config.BaseURL) != "" {
		endpoint = req.Config.BaseURL
	}
	if req.ConnData != nil {
		if u, ok := req.ConnData["baseUrl"].(string); ok && strings.TrimSpace(u) != "" {
			endpoint = strings.TrimSpace(u)
		}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("User-Agent", gptmeBrowserUA)
	// The web client sends these; the endpoint reads them as same-origin
	// browser context (xrouter's executor sends the same pair).
	httpReq.Header.Set("Origin", "https://gpt.me")
	httpReq.Header.Set("Referer", "https://gpt.me/chat")

	client := req.Client
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "gptme: upstream error: "+err.Error())
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		handlerutil.WriteJSONError(w, resp.StatusCode, fmt.Sprintf("gptme: upstream error %d: %s", resp.StatusCode, string(bodyBytes)))
		return &proxy.UpstreamError{StatusCode: resp.StatusCode, Body: bodyBytes}
	}

	return streamGptmeResponse(w, resp.Body, model, req.IsStream, len(payloadBytes)/4)
}

// streamGptmeResponse forwards gpt.me's SSE the way xrouter's transformGptMeSSE
// does: billing/credit frames carry no choices and are dropped, the model is
// rewritten to the one the client asked for, the upstream provider field is
// removed, and exactly one [DONE] terminates the stream. For a non-streaming
// caller it aggregates instead, and an empty answer is a 502.
func streamGptmeResponse(w http.ResponseWriter, upstream io.Reader, model string, isStream bool, promptTokens int) error {
	scanner := bufio.NewScanner(upstream)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	flusher, isFlusher := w.(http.Flusher)
	if isStream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
		if isFlusher {
			flusher.Flush()
		}
	}

	var accumulated strings.Builder
	var streamErr error
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var frame map[string]any
		if err := json.Unmarshal([]byte(data), &frame); err != nil {
			continue
		}
		if rawErr, ok := frame["error"]; ok && rawErr != nil {
			streamErr = fmt.Errorf("gpt.me stream error: %v", rawErr)
			break
		}
		choices, _ := frame["choices"].([]any)
		if len(choices) == 0 {
			continue
		}
		if ch, ok := choices[0].(map[string]any); ok {
			if delta, ok := ch["delta"].(map[string]any); ok {
				if text, ok := delta["content"].(string); ok {
					accumulated.WriteString(text)
				}
			}
		}
		frame["model"] = model
		delete(frame, "provider")
		frameBytes, err := json.Marshal(frame, json.Deterministic(true))
		if err != nil {
			continue
		}
		if isStream {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", frameBytes)
			if isFlusher {
				flusher.Flush()
			}
		}
	}

	if isStream {
		// A client that never sees [DONE] waits forever, so it is emitted even
		// when the upstream stream ended early.
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if isFlusher {
			flusher.Flush()
		}
		if streamErr != nil {
			return streamErr
		}
		return scanner.Err()
	}

	fullText := accumulated.String()
	if strings.TrimSpace(fullText) == "" {
		handlerutil.WriteJSON(w, http.StatusBadGateway, map[string]any{
			"error": map[string]string{"code": "empty_answer", "message": "gpt.me returned no answer"},
		})
		return nil
	}
	completionTokens := (len(fullText) + 3) / 4
	fullResp := map[string]any{
		"id": fmt.Sprintf("chatcmpl-gptme-%d", time.Now().UnixMilli()), "object": "chat.completion", "created": time.Now().Unix(), "model": model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]string{"role": "assistant", "content": fullText},
			"finish_reason": "stop",
		}},
		"usage": map[string]int{
			"prompt_tokens":     promptTokens,
			"completion_tokens": completionTokens,
			"total_tokens":      promptTokens + completionTokens,
		},
	}
	handlerutil.WriteJSON(w, http.StatusOK, fullResp)
	return nil
}

// gptmeDelta extracts the text delta from one SSE data payload, tolerating the
// OpenAI chunk shape and a few flatter variants.
func gptmeDelta(data string) string {
	var event map[string]any
	if json.Unmarshal([]byte(data), &event) != nil {
		return ""
	}
	if choices, ok := event["choices"].([]any); ok && len(choices) > 0 {
		if ch, ok := choices[0].(map[string]any); ok {
			if d, ok := ch["delta"].(map[string]any); ok {
				if c, ok := d["content"].(string); ok {
					return c
				}
			}
			if msg, ok := ch["message"].(map[string]any); ok {
				if c, ok := msg["content"].(string); ok {
					return c
				}
			}
		}
	}
	if c, ok := event["content"].(string); ok {
		return c
	}
	return ""
}
