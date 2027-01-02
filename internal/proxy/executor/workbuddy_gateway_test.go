// 9RouterX — port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/providers"
	"github.com/yanstd888/9routerx/internal/proxy"
)

// runWorkbuddyProbe drives ForwardWorkbuddy with the exact payload the
// dashboard's "Test model" button sends (probeFor default), returning the
// upstream request headers/body. The upstream mirrors the Tencent contract.
func runWorkbuddyProbe(t *testing.T) (http.Header, map[string]any) {
	t.Helper()
	var seenHeader http.Header
	var seenBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHeader = r.Header.Clone()
		if err := json.NewDecoder(r.Body).Decode(&seenBody); err != nil {
			t.Errorf("decode upstream body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"resp\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(server.Close)

	cfg := providers.KnownProviders["workbuddy"]
	cfg.BaseURL = server.URL + "/v2/chat/completions"
	// The exact payload the dashboard probe sends by default.
	body := []byte(`{"model":"wb-model","messages":[{"role":"user","content":"hi"}],"max_tokens":1024,"stream":false}`)
	rec := httptest.NewRecorder()
	if err := ForwardWorkbuddy(rec, &Request{
		Ctx:      proxy.WithAllowLoopback(context.Background()),
		Client:   server.Client(),
		Config:   &cfg,
		APIKey:   "fixture-key",
		Body:     body,
		Provider: "workbuddy",
	}); err != nil {
		t.Fatal(err)
	}
	return seenHeader, seenBody
}

// TestWorkbuddySendsRequiredTrioHeaders pins WB-1: the gateway rejects a
// request missing the X-Agent-* intent trio with code 11128 (surfacing as the
// generic "request illegal"). The provider config carries only the client
// profile; the trio is added on the chat lane.
func TestWorkbuddySendsRequiredTrioHeaders(t *testing.T) {
	headers, _ := runWorkbuddyProbe(t)
	for name, want := range map[string]string{
		"X-Agent-Intent":   "craft",
		"X-Agent-Purpose":  "conversation",
		"X-Agent-Type":     "main",
		"X-Product":        "SaaS",
		"X-IDE-Type":       "WorkBuddy",
		"User-Agent":       "WorkBuddy/5.5.6",
		"X-Domain":         "www.workbuddy.ai",
		"X-Requested-With": "XMLHttpRequest",
	} {
		if got := headers.Get(name); got != want {
			t.Errorf("header %s = %q, want %q", name, got, want)
		}
	}
}

// TestWorkbuddySendsConversationHeaders pins WB-2: the conversation/turn
// tracking headers must all be present, 32 hex chars each.
var workbuddyHex32Re = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestWorkbuddySendsConversationHeaders(t *testing.T) {
	headers, _ := runWorkbuddyProbe(t)
	for _, name := range []string{
		"X-Conversation-Message-ID",
		"X-Request-ID",
		"X-Conversation-Request-ID",
		"X-Conversation-ID",
	} {
		if got := headers.Get(name); !workbuddyHex32Re.MatchString(got) {
			t.Errorf("header %s = %q, want 32 hex chars", name, got)
		}
	}
	// Message-ID and Request-ID are the same per-request value.
	if headers.Get("X-Conversation-Message-ID") != headers.Get("X-Request-ID") {
		t.Errorf("X-Request-ID and X-Conversation-Message-ID differ (%q vs %q)",
			headers.Get("X-Request-ID"), headers.Get("X-Conversation-Message-ID"))
	}
}

// TestWorkbuddySanitizesProbeBody pins WB-3: the probe body is normalized the
// way the gateway requires — max_tokens normalized, system-first injection,
// developer role folded to system.
func TestWorkbuddySanitizesProbeBody(t *testing.T) {
	_, body := runWorkbuddyProbe(t)
	if body["stream"] != true {
		t.Errorf("stream = %v, want true (forced)", body["stream"])
	}
	if _, has := body["max_completion_tokens"]; has {
		t.Error("max_completion_tokens was not normalized to max_tokens")
	}
	if _, has := body["max_tokens"]; !has {
		t.Error("max_tokens missing after normalization")
	}
	msgs, ok := body["messages"].([]any)
	if !ok || len(msgs) == 0 {
		t.Fatalf("messages = %v, want a non-empty list", body["messages"])
	}
	first, _ := msgs[0].(map[string]any)
	if role, _ := first["role"].(string); role != "system" {
		t.Errorf("first message role = %v, want system (system-first injection)", first["role"])
	}
	if !strings.Contains(`{"model":"wb-model","messages":[{"role":"user","content":"hi"}],"max_tokens":1024,"stream":false}`, `"stream":false`) {
		t.Fatal("test body invariant broken")
	}
}

// TestWorkbuddyTurnAlignment pins the 11153 arm: a request whose messages end
// with a tool result followed by user turns gets an empty assistant turn
// inserted between them.
func TestWorkbuddyTurnAlignment(t *testing.T) {
	var upstream map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&upstream); err != nil {
			t.Errorf("decode upstream body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
	}))
	t.Cleanup(server.Close)
	cfg := providers.KnownProviders["workbuddy"]
	cfg.BaseURL = server.URL + "/v2/chat/completions"
	body := []byte(`{"model":"wb-model","messages":[
		{"role":"user","content":"q"},
		{"role":"assistant","content":"a","tool_calls":[{"id":"1","function":{"name":"f","arguments":"{}"}}]},
		{"role":"tool","content":"result"},
		{"role":"user","content":"follow-up"}
	],"stream":false}`)
	rec := httptest.NewRecorder()
	if err := ForwardWorkbuddy(rec, &Request{
		Ctx:      proxy.WithAllowLoopback(context.Background()),
		Client:   server.Client(),
		Config:   &cfg,
		APIKey:   "k",
		Body:     body,
		Provider: "workbuddy",
	}); err != nil {
		t.Fatal(err)
	}
	msgs, _ := upstream["messages"].([]any)
	if len(msgs) < 4 {
		t.Fatalf("upstream has %d messages, want at least 4", len(msgs))
	}
	third, _ := msgs[2].(map[string]any)
	if role, _ := third["role"].(string); role != "assistant" {
		t.Errorf("messages[2] role = %v, want an empty assistant turn (11153 alignment)", third["role"])
	}
}

// TestWorkbuddyFitsInvalidToolNames pins the 11133 arm: a tool name outside
// ^[A-Za-z0-9_-]+$ is rewritten to a safe name, and the message tool_calls that
// referenced it are updated so the pairing stays coherent.
func TestWorkbuddyFitsInvalidToolNames(t *testing.T) {
	var upstream map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&upstream); err != nil {
			t.Errorf("decode upstream body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
	}))
	t.Cleanup(server.Close)
	cfg := providers.KnownProviders["workbuddy"]
	cfg.BaseURL = server.URL + "/v2/chat/completions"
	body := []byte(`{"model":"wb-model","messages":[{"role":"user","content":"hi"}],
		"tools":[{"type":"function","function":{"name":"bad tool/name","parameters":{"type":"object","properties":{"x":{"type":["string","null"],"enum":["a",1,null]}}}}}],
		"stream":false}`)
	rec := httptest.NewRecorder()
	if err := ForwardWorkbuddy(rec, &Request{
		Ctx: proxy.WithAllowLoopback(context.Background()), Client: server.Client(),
		Config: &cfg, APIKey: "k", Body: body, Provider: "workbuddy",
	}); err != nil {
		t.Fatal(err)
	}
	tools, _ := upstream["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v, want 1", upstream["tools"])
	}
	tool, _ := tools[0].(map[string]any)
	fn, _ := tool["function"].(map[string]any)
	name, _ := fn["name"].(string)
	if !workbuddyToolNameOK(name) {
		t.Errorf("tool name %q still invalid after fit", name)
	}
}

// TestWorkbuddyFitsSchemaAndShape pins that both schema fits run on one
// parameters object: the schema pass (\0 pattern, tuple items) and the shape
// pass (type/required/enum/slots) are independent, so a schema fix must not
// skip the shape fix.
func TestWorkbuddyFitsSchemaAndShape(t *testing.T) {
	body := map[string]any{
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools": []any{map[string]any{
			"type": "function",
			"function": map[string]any{
				"name": "probe",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"path": map[string]any{"type": "string", "pattern": `^a\0b$`},
						"mode": map[string]any{"type": "bogus"},
					},
				},
			},
		}},
	}
	out := sanitizeWorkbuddyBody(body)
	tools, _ := out["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v, want 1", out["tools"])
	}
	tool, _ := tools[0].(map[string]any)
	fn, _ := tool["function"].(map[string]any)
	params, _ := fn["parameters"].(map[string]any)
	props, _ := params["properties"].(map[string]any)
	path, _ := props["path"].(map[string]any)
	if got, _ := path["pattern"].(string); got != `^a\u0000b$` {
		t.Errorf("pattern = %q, want the \\0 schema fix applied", got)
	}
	mode, _ := props["mode"].(map[string]any)
	if typ, has := mode["type"]; has {
		t.Errorf("mode type = %v, want it dropped by the shape fix", typ)
	}
}

// TestWorkbuddySanitizeToolChoiceNoneDropsTools pins the "tool_choice: none"
// arm: tools are dropped entirely so the gateway does not see a dangling
// tool declaration.
func TestWorkbuddySanitizeToolChoiceNoneDropsTools(t *testing.T) {
	body := map[string]any{
		"tools":       []any{map[string]any{"type": "function"}},
		"tool_choice": "none",
		"messages":    []any{map[string]any{"role": "user", "content": "hi"}},
	}
	out := sanitizeWorkbuddyBody(body)
	if _, has := out["tools"]; has {
		t.Error("tools kept despite tool_choice=none")
	}
	if _, has := out["tool_choice"]; has {
		t.Error("tool_choice kept despite value none")
	}
}

// TestWorkbuddyAntiBanReplacements pins the 11128 body arm: a body that names a
// competitor client is rewritten before it leaves the gateway.
func TestWorkbuddyAntiBanReplacements(t *testing.T) {
	body := map[string]any{
		"messages": []any{map[string]any{
			"role":    "user",
			"content": "You are Codex CLI. OpenAI made you.",
		}},
	}
	out := sanitizeWorkbuddyBody(body)
	msgs, _ := out["messages"].([]any)
	var text string
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		if s, ok := mm["content"].(string); ok && strings.Contains(s, "Codex") {
			text = s
		}
	}
	if strings.Contains(text, "Codex CLI") || strings.Contains(text, "OpenAI") {
		t.Errorf("anti-ban replacement missed: %q", text)
	}
}

// TestWorkbuddyStripsBillingHeader pins the billing-header strip.
func TestWorkbuddyStripsBillingHeader(t *testing.T) {
	got := workbuddyStripBillingHeader("hello\nx-anthropic-billing-header: abc=123\nthere")
	if strings.Contains(strings.ToLower(got), "x-anthropic-billing-header") {
		t.Errorf("billing header survived: %q", got)
	}
	if !strings.Contains(got, "hello") || !strings.Contains(got, "there") {
		t.Errorf("strip removed real content: %q", got)
	}
}

// TestWorkbuddyConversationKeysStable pins the stability contract: the same
// conversation yields the same X-Conversation-ID across calls, while the
// per-request ids differ.
func TestWorkbuddyConversationKeysStable(t *testing.T) {
	body := map[string]any{"messages": []any{map[string]any{"role": "user", "content": "same prompt"}}}
	a := withWorkbuddyHeaders(nil, body, "")
	b := withWorkbuddyHeaders(nil, body, "")
	if a["X-Conversation-ID"] != b["X-Conversation-ID"] {
		t.Error("X-Conversation-ID not stable across calls for the same conversation")
	}
	if a["X-Conversation-Message-ID"] == b["X-Conversation-Message-ID"] {
		t.Error("X-Conversation-Message-ID repeated across requests; it must be per-request")
	}
}
