// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	json "encoding/json/v2"

	"9routerx/proxy/internal/translator"
)

func TestResolveGptmeModel(t *testing.T) {
	cases := map[string]string{
		"":                   gptmeDefaultModel,
		"auto":               gptmeDefaultModel,
		"luna":               "gpt-6-luna",
		"gptme/terra":        "gpt-6-1-terra",
		"openai/GPT-6 Terra": "gpt-6-1-terra",
		"gpt-6.0":            "gpt-6-luna",
		"gpt_6_1_terra":      "gpt-6-1-terra",
		"unknown-model-xyz":  gptmeDefaultModel,
	}
	for in, want := range cases {
		got, err := resolveGptmeModel(in)
		if err != nil {
			t.Errorf("resolveGptmeModel(%q) error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("resolveGptmeModel(%q) = %q, want %q", in, got, want)
		}
	}
	// The locked model must error, not silently swap.
	if _, err := resolveGptmeModel("gpt-6-sol"); err == nil {
		t.Error("gpt-6-sol must be refused with an error, not silently swapped")
	}
}

func TestBuildGptmePayload(t *testing.T) {
	msgs := []translator.OpenAIMessage{
		{Role: "system", Content: "be brief"},
		{Role: "user", Content: "hello"},
		{Role: "user", Content: "again"}, // same role as previous -> merged
	}
	p := buildGptmePayload("gpt-6-luna", msgs)
	if p["model"] != "gpt-6-luna" {
		t.Errorf("model = %v", p["model"])
	}
	// The system text is the top-level role, not a message (xrouter parity).
	if p["role"] != "be brief" {
		t.Errorf("role = %v, want the system text", p["role"])
	}
	turns, _ := p["messages"].([]gptmeMessage)
	if len(turns) != 1 {
		t.Fatalf("turns = %d, want 1 (merged user)", len(turns))
	}
	if turns[0].Role != "user" {
		t.Errorf("turn role = %q", turns[0].Role)
	}
	if s, _ := turns[0].Content.(string); !strings.Contains(s, "hello") || !strings.Contains(s, "again") {
		t.Errorf("merged content = %q, want both messages", turns[0].Content)
	}
}

func TestBuildGptmePayloadRoleCap(t *testing.T) {
	limit := strings.Repeat("a", 2000)
	prefix := strings.Repeat("b", 1992)
	multibyte := strings.Repeat("界", 1999) + "\U0001F642"
	history := strings.Repeat("x", 10001)
	wantMessages := []gptmeMessage{
		{Role: "user", Content: history},
		{Role: "assistant", Content: "answer"},
	}
	tests := []struct {
		name    string
		prompts []translator.OpenAIMessage
		want    string
	}{
		{"5000 ASCII characters", []translator.OpenAIMessage{{Role: "system", Content: limit + strings.Repeat("z", 3000)}}, limit},
		{"exactly 2000", []translator.OpenAIMessage{{Role: "system", Content: limit}}, limit},
		{"empty system", []translator.OpenAIMessage{{Role: "system", Content: ""}}, ""},
		{"no system", nil, ""},
		{"joined prompts include separators", []translator.OpenAIMessage{
			{Role: "system", Content: "  " + prefix},
			{Role: "system", Content: "cd"},
			{Role: "developer", Content: "efgh"},
		}, prefix + "\n\ncd\n\nef"},
		{"CJK and emoji", []translator.OpenAIMessage{{Role: "system", Content: multibyte + "尾"}}, multibyte},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			messages := append(tt.prompts,
				translator.OpenAIMessage{Role: "user", Content: history},
				translator.OpenAIMessage{Role: "assistant", Content: "answer"},
			)
			payload := buildGptmePayload("gpt-6-luna", messages)
			role, ok := payload["role"].(string)
			if !ok || !utf8.ValidString(role) {
				t.Fatal("role must be present as a valid UTF-8 string")
			}
			if role != tt.want {
				t.Errorf("role prefix mismatch: got %d runes, want %d", utf8.RuneCountInString(role), utf8.RuneCountInString(tt.want))
			}
			if !reflect.DeepEqual(payload["messages"], wantMessages) {
				t.Error("role cap changed the conversation history")
			}
		})
	}
}

func TestMergeGptmeContentKeepsImageParts(t *testing.T) {
	img := []any{map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:x"}}}
	merged := mergeGptmeContent("see this", img)
	parts, ok := merged.([]any)
	if !ok {
		t.Fatalf("merged = %T, want parts array", merged)
	}
	var hasImage, hasText bool
	for _, p := range parts {
		if m, ok := p.(map[string]any); ok {
			switch m["type"] {
			case "image_url":
				hasImage = true
			case "text":
				hasText = true
			}
		}
	}
	if !hasImage || !hasText {
		t.Errorf("merged parts lost content: image=%v text=%v (%v)", hasImage, hasText, parts)
	}
}

func TestGptmeDelta(t *testing.T) {
	cases := map[string]string{
		`{"choices":[{"delta":{"content":"hi"}}]}`:     "hi",
		`{"choices":[{"message":{"content":"full"}}]}`: "full",
		`{"content":"flat"}`:                           "flat",
		`{"choices":[{"delta":{"role":"assistant"}}]}`: "",
		`not json`: "",
	}
	for in, want := range cases {
		if got := gptmeDelta(in); got != want {
			t.Errorf("gptmeDelta(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestForwardGptmeLockedModelAnswers403 pins the refusal shape: the locked
// model is a 403 model_locked (what xrouter's executor returns), not a generic
// 400, and it never reaches the network.
func TestForwardGptmeLockedModelAnswers403(t *testing.T) {
	rec := httptest.NewRecorder()
	req := &Request{Body: []byte(`{"model":"gpt-6-sol","messages":[{"role":"user","content":"hi"}]}`)}
	_ = ForwardGptme(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	var parsed struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil || parsed.Error.Code != "model_locked" {
		t.Fatalf("body = %s, want error.code model_locked (err %v)", rec.Body.String(), err)
	}
}

// TestMergeGptmeTurns pins xrouter's merge contract: empty turns are dropped,
// two text turns join with a blank line, and a leading non-user turn is
// removed (the backend wants the transcript to open with the user).
func TestMergeGptmeTurns(t *testing.T) {
	out := mergeGptmeTurns([]gptmeMessage{
		{Role: "assistant", Content: "leading"},
		{Role: "user", Content: "one"},
		{Role: "user", Content: "two"},
		{Role: "assistant", Content: ""},
		{Role: "assistant", Content: "answer"},
	})
	if len(out) != 2 {
		t.Fatalf("got %d turns, want 2 (merged user + answer): %+v", len(out), out)
	}
	if out[0].Role != "user" {
		t.Errorf("first turn role = %q, want user", out[0].Role)
	}
	if out[0].Content != "one\n\ntwo" {
		t.Errorf("merged content = %q, want %q", out[0].Content, "one\n\ntwo")
	}
}

// TestBuildGptmePayloadShape pins the xrouter payload: system text moves to the
// top-level role (not a message), images keep only image_url parts, and tool
// calls/results become transcript lines in place.
func TestBuildGptmePayloadShape(t *testing.T) {
	payload := buildGptmePayload("gpt-6-luna", []translator.OpenAIMessage{
		{Role: "system", Content: "be brief"},
		{Role: "user", Content: []any{
			map[string]any{"type": "text", "text": "look"},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:x"}},
		}},
		{Role: "assistant", Content: "", ToolCalls: []translator.OpenAIToolCall{
			{ID: "call-1", Function: translator.OpenAIFunctionCall{Name: "lookup", Arguments: `{"q":1}`}},
		}},
		{Role: "tool", ToolCallID: "call-1", Content: "result-1"},
	})
	if payload["role"] != "be brief" {
		t.Errorf("role = %q, want the system text", payload["role"])
	}
	turns, _ := payload["messages"].([]gptmeMessage)
	if len(turns) != 3 {
		t.Fatalf("messages = %d turns, want 3: %+v", len(turns), turns)
	}
	if turns[0].Role != "user" {
		t.Fatalf("first turn role = %q", turns[0].Role)
	}
	parts, ok := turns[0].Content.([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("user parts = %#v, want image_url + text", turns[0].Content)
	}
	if p, _ := parts[0].(map[string]any); p["type"] != "image_url" {
		t.Errorf("first part = %v, want image_url", parts[0])
	}
	if !strings.Contains(turns[1].Content.(string), "[tool call call-1] lookup") {
		t.Errorf("assistant tool call = %q", turns[1].Content)
	}
	if turns[2].Role != "user" || !strings.Contains(turns[2].Content.(string), "result-1") {
		t.Errorf("tool result turn = %+v", turns[2])
	}

	empty := buildGptmePayload("m", nil)
	turns, _ = empty["messages"].([]gptmeMessage)
	if len(turns) != 1 || turns[0].Content != "hi" {
		t.Errorf("empty payload turns = %+v, want one hi", turns)
	}
}

// TestGptmeStreamTransform pins the SSE transform: credit frames (no choices)
// are dropped, the model is rewritten to the client's, and exactly one [DONE]
// is emitted even when upstream sends none.
func TestGptmeStreamTransform(t *testing.T) {
	upstream := strings.Join([]string{
		`data: {"credits":42}`,
		`data: {"model":"upstream-slug","provider":"x","choices":[{"index":0,"delta":{"content":"He"}}]}`,
		`data: {"choices":[{"index":0,"delta":{"content":"llo"}}]}`,
		``,
	}, "\n")
	rec := httptest.NewRecorder()
	if err := streamGptmeResponse(rec, strings.NewReader(upstream), "gpt-6-luna", true, 0); err != nil {
		t.Fatalf("stream: %v", err)
	}
	body := rec.Body.String()
	if strings.Contains(body, "credits") {
		t.Errorf("credit frame leaked: %s", body)
	}
	if strings.Contains(body, "upstream-slug") || strings.Contains(body, `"provider"`) {
		t.Errorf("model/provider not rewritten: %s", body)
	}
	if got := strings.Count(body, "[DONE]"); got != 1 {
		t.Errorf("[DONE] emitted %d times, want 1:\n%s", got, body)
	}
	if !strings.Contains(body, `"content":"He"`) || !strings.Contains(body, `"content":"llo"`) {
		t.Errorf("content frames lost:\n%s", body)
	}
}

// TestGptmeNonStreamEmptyAnswer pins the 502: an upstream stream with no
// content is not a successful empty completion.
func TestGptmeNonStreamEmptyAnswer(t *testing.T) {
	rec := httptest.NewRecorder()
	_ = streamGptmeResponse(rec, strings.NewReader("data: {\"credits\":1}\n"), "m", false, 0)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 for an empty answer: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "empty_answer") {
		t.Errorf("body = %s, want code empty_answer", rec.Body.String())
	}
}
