// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package executor

import (
	stdjson "encoding/json"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/proxy"
)

// claudeTestEnv aims the executor at a fake claude.ai endpoint through the
// plain doer (CLAUDE_WEB_PLAIN_HTTP=1), so headers, payload handling, and the
// stream adaptation are exercised without the browser-fingerprint TLS stack
// and without touching claude.ai.
func claudeTestEnv(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	t.Setenv("CLAUDE_WEB_PLAIN_HTTP", "1")
	claudeResetTransport()
	t.Cleanup(claudeResetTransport)
	site := httptest.NewServer(handler)
	t.Cleanup(site.Close)
	prevChat := claudeWebChatURL
	claudeWebChatURL = site.URL
	t.Cleanup(func() { claudeWebChatURL = prevChat })
	prevNew, prevConv := claudeWebNewConversationURL, claudeWebConversationURL
	claudeWebNewConversationURL = site.URL + "/orgs/%s/chat_conversations"
	claudeWebConversationURL = site.URL + "/orgs/%s/chat_conversations/%s"
	t.Cleanup(func() { claudeWebNewConversationURL, claudeWebConversationURL = prevNew, prevConv })

	prevEnabled := ClaudeWebEnabled()
	SetClaudeWebEnabled(true)
	t.Cleanup(func() { SetClaudeWebEnabled(prevEnabled) })

	claudeWebResetSessionState()
	t.Cleanup(claudeWebResetSessionState)
	return site
}

func claudeTestRequest(t *testing.T, body string, apiKey string) (*httptest.ResponseRecorder, *Request) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := &Request{
		Ctx:          t.Context(),
		Body:         []byte(body),
		APIKey:       apiKey,
		IsStream:     true,
		ConnectionID: "claude-test-" + apiKey[:min(8, len(apiKey))],
	}
	return rec, req
}

// TestClaudeWebDisabledByDefault pins the opt-in contract: the lane is OFF
// unless the env var or the dashboard toggle says otherwise, and a disabled
// request is refused before any network traffic.
func TestClaudeWebDisabledByDefault(t *testing.T) {
	t.Setenv("CLAUDE_WEB_PLAIN_HTTP", "1")
	claudeResetTransport()
	t.Cleanup(claudeResetTransport)
	prevChat := claudeWebChatURL
	claudeWebChatURL = "http://127.0.0.1:1/never-called"
	t.Cleanup(func() { claudeWebChatURL = prevChat })
	prevEnabled := ClaudeWebEnabled()
	SetClaudeWebEnabled(false)
	t.Cleanup(func() { SetClaudeWebEnabled(prevEnabled) })

	rec, req := claudeTestRequest(t, `{"model":"claude-web","messages":[{"role":"user","content":"hi"}],"stream":true}`, "sk-test")
	err := ForwardClaudeWeb(rec, req)
	if err == nil {
		t.Fatal("disabled lane accepted a request")
	}
	var ue *proxy.UpstreamError
	if !errors.As(err, &ue) {
		t.Fatalf("error = %T, want *proxy.UpstreamError", err)
	}
	if ue.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", ue.StatusCode)
	}
	if !strings.Contains(string(ue.Body), "claude_web_disabled") {
		t.Errorf("body = %s, want the claude_web_disabled code", ue.Body)
	}
}

// TestClaudeWebCookieHeader covers the cookie shapes the operator may paste.
func TestClaudeWebCookieHeader(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"bare value", "sk-ant-sid01-abc", "sessionKey=sk-ant-sid01-abc"},
		{"full pair", "sessionKey=sk-ant-sid01-abc", "sessionKey=sk-ant-sid01-abc"},
		{"full header passthrough", "sessionKey=sk-ant-sid01-abc; intercom-id=xyz", "sessionKey=sk-ant-sid01-abc; intercom-id=xyz"},
		{"cookie label stripped", "Cookie: sessionKey=sk-ant-sid01-abc", "sessionKey=sk-ant-sid01-abc"},
		{"placeholder anonymous", "anonymous", ""},
		{"placeholder public", "public", ""},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClaudeWebCookieHeader(tt.input); got != tt.want {
				t.Errorf("ClaudeWebCookieHeader(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
	if got := ClaudeWebSessionKey("sessionKey=sk-ant-sid01-abc; other=1"); got != "sk-ant-sid01-abc" {
		t.Errorf("ClaudeWebSessionKey = %q, want the sessionKey value", got)
	}
}

// TestClaudeIsCloudflareChallenge pins the interstitial markers.
func TestClaudeIsCloudflareChallenge(t *testing.T) {
	if !ClaudeIsCloudflareChallenge("Just a moment...") {
		t.Error("challenge marker missed")
	}
	if ClaudeIsCloudflareChallenge(`{"error":{"message":"rate limited"}}`) {
		t.Error("plain error read as a challenge")
	}
}

// TestForwardClaudeWebStream exercises the full turn against a fake upstream:
// request headers, the conversation reuse, the OpenAI chunk shape, and the
// local usage estimate.
func TestForwardClaudeWebStream(t *testing.T) {
	var gotCookie, gotUA string
	var turnCount int
	site := claudeTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		gotUA = r.Header.Get("User-Agent")
		turnCount++
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: {\"completion\":\"hello \"}\n\ndata: {\"completion\":\"from claude\"}\n\ndata: [DONE]\n\n"))
	})
	_ = site

	rec, req := claudeTestRequest(t, `{"model":"claude-web","messages":[{"role":"user","content":"hi there"}],"stream":true}`, "sk-ant-sid01-abc")
	req.ResponseBuf = &strings.Builder{}
	if err := ForwardClaudeWeb(rec, req); err != nil {
		t.Fatalf("forward: %v", err)
	}

	if gotCookie != "sessionKey=sk-ant-sid01-abc" {
		t.Errorf("upstream cookie = %q, want sessionKey=sk-ant-sid01-abc", gotCookie)
	}
	if gotUA != claudeWebUserAgent {
		t.Errorf("upstream UA = %q, want the consistent Chrome identity", gotUA)
	}
	if turnCount != 1 {
		t.Errorf("upstream turns = %d, want 1", turnCount)
	}

	body := rec.Body.String()
	if !strings.Contains(body, `"claude-web"`) {
		t.Errorf("chunks carry the model: %s", body)
	}
	if !strings.Contains(body, `"content":"hello "`) || !strings.Contains(body, `"content":"from claude"`) {
		t.Errorf("deltas missing: %s", body)
	}
	if !strings.Contains(body, `"finish_reason":"stop"`) || !strings.Contains(body, "data: [DONE]") {
		t.Errorf("terminal chunk missing: %s", body)
	}
	if !strings.Contains(body, `"prompt_tokens"`) || !strings.Contains(body, `"completion_tokens"`) {
		t.Errorf("local usage estimate missing: %s", body)
	}
	// ResponseBuf captured the answer text for token accounting.
	if req.ResponseBuf.(*strings.Builder).String() != "hello from claude" {
		t.Errorf("response buffer = %q, want the full answer", req.ResponseBuf.(*strings.Builder).String())
	}
}

// TestForwardClaudeWebMissingCookie refuses the turn with the actionable
// message before any upstream call.
func TestForwardClaudeWebMissingCookie(t *testing.T) {
	claudeTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("upstream must not be called without a cookie")
	})
	rec, req := claudeTestRequest(t, `{"messages":[{"role":"user","content":"hi"}],"stream":false}`, "anonymous")
	err := ForwardClaudeWeb(rec, req)
	if err == nil {
		t.Fatal("missing cookie accepted")
	}
	var ue *proxy.UpstreamError
	if !errors.As(err, &ue) || ue.StatusCode != http.StatusUnauthorized {
		t.Fatalf("err = %v, want 401 UpstreamError", err)
	}
	if !strings.Contains(string(ue.Body), "missing_session") {
		t.Errorf("body = %s, want missing_session", ue.Body)
	}
}

// TestForwardClaudeWebRefusals covers the failure classifiers.
func TestForwardClaudeWebRefusals(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantSub string
	}{
		{"cloudflare", http.StatusForbidden, "<html>Just a moment...</html>", "Cloudflare challenge"},
		{"expired", http.StatusUnauthorized, `{"error":"unauthenticated"}`, "sessionKey cookie may be expired"},
		{"rate limited", http.StatusTooManyRequests, `{"error":"too many"}`, "rate limited by claude.ai"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claudeTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			rec, req := claudeTestRequest(t, `{"messages":[{"role":"user","content":"hi"}],"stream":false}`, "sk-ant-sid01-abc")
			err := ForwardClaudeWeb(rec, req)
			if err == nil {
				t.Fatalf("%s: turn accepted a refusal", tt.name)
			}
			var ue *proxy.UpstreamError
			if !errors.As(err, &ue) {
				t.Fatalf("%s: err = %T, want UpstreamError", tt.name, err)
			}
			if !strings.Contains(string(ue.Body), tt.wantSub) {
				t.Errorf("%s: body = %s, want it to mention %q", tt.name, ue.Body, tt.wantSub)
			}
		})
	}
}

// TestForwardClaudeWebErrorLeavesOneJSONBody pins the writer contract on a
// failed turn: the fallback ladder retries on the same ResponseWriter, so the
// executor must not write a body the caller's terminal error would be appended
// to. One upstream 401 must leave exactly one JSON document on the recorder.
func TestForwardClaudeWebErrorLeavesOneJSONBody(t *testing.T) {
	claudeTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthenticated"}`))
	})
	rec, req := claudeTestRequest(t, `{"messages":[{"role":"user","content":"hi"}],"stream":false}`, "sk-test")

	// Two attempts model the ladder failing over to the next connection.
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		lastErr = ForwardClaudeWeb(rec, req)
		if rec.Body.Len() != 0 {
			t.Fatalf("attempt %d: executor wrote %q; the caller owns the response", attempt, rec.Body.String())
		}
	}
	var ue *proxy.UpstreamError
	if !errors.As(lastErr, &ue) {
		t.Fatalf("err = %v, want *proxy.UpstreamError", lastErr)
	}
	if ue.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", ue.StatusCode)
	}

	// The caller writes the terminal body exactly once.
	handlerutil.WriteJSONError(rec, ue.StatusCode, string(ue.Body))

	dec := stdjson.NewDecoder(rec.Body)
	var first map[string]any
	if err := dec.Decode(&first); err != nil {
		t.Fatalf("decode first body: %v", err)
	}
	var second map[string]any
	if err := dec.Decode(&second); !errors.Is(err, io.EOF) {
		t.Fatalf("second JSON body on the recorder (err = %v): %s", err, rec.Body.String())
	}
}

// TestClaudeWebConversationRetiredAfterTurn pins the lifecycle: a completed
// turn queues its conversation for deletion, so the next turn creates a fresh
// one instead of appending to a thread that is about to disappear.
func TestClaudeWebConversationRetiredAfterTurn(t *testing.T) {

	var creations int
	site := claudeTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat_conversations") && r.Method == http.MethodPost {
			creations++
			_, _ = w.Write([]byte(`{"uuid":"conv-123"}`))
			return
		}
		_, _ = w.Write([]byte("data: {\"completion\":\"ok\"}\n\ndata: [DONE]\n\n"))
	})
	_ = site

	// Each turn creates its conversation and retires it; the delete queue then
	// invalidates the cache entry, so the second turn cannot reuse it.
	rec1 := httptest.NewRecorder()
	req1 := &Request{Ctx: t.Context(), Body: []byte(`{"messages":[{"role":"user","content":"one"}],"stream":false}`), APIKey: "sk-ant-sid01-abc", ConnectionID: "claude-reuse-test", ConnData: map[string]any{"organizationId": "org-1"}}
	if err := ForwardClaudeWeb(rec1, req1); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	rec2 := httptest.NewRecorder()
	req2 := &Request{Ctx: t.Context(), Body: []byte(`{"messages":[{"role":"user","content":"two"}],"stream":false}`), APIKey: "sk-ant-sid01-abc", ConnectionID: "claude-reuse-test", ConnData: map[string]any{"organizationId": "org-1"}}
	if err := ForwardClaudeWeb(rec2, req2); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	if creations != 2 {
		t.Errorf("conversations created = %d, want 2 (a retired conversation must not be reused)", creations)
	}
	claudeWebResetSessionState()
}

// TestClaudeWebConversationCacheInvalidatedOnDelete pins the cache lifecycle:
// the id is reused while cached, dropped as soon as it is queued for deletion,
// and scoped to the connection's organization and cookie.
func TestClaudeWebConversationCacheInvalidatedOnDelete(t *testing.T) {
	var creations int
	claudeTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/chat_conversations") {
			creations++
			_, _ = fmt.Fprintf(w, `{"uuid":"conv-%d"}`, creations)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	req := &Request{Ctx: t.Context(), ConnectionID: "claude-cache-test", ConnData: map[string]any{"organizationId": "org-1"}}
	cookie := "sessionKey=test"

	first, err := ensureClaudeWebConversation(t.Context(), req, cookie, req.ConnectionID)
	if err != nil || first == "" {
		t.Fatalf("ensure 1 = %q, %v; want a created id", first, err)
	}
	again, err := ensureClaudeWebConversation(t.Context(), req, cookie, req.ConnectionID)
	if err != nil || again != first {
		t.Fatalf("ensure 2 = %q, %v; want the cached id %q", again, err, first)
	}
	if creations != 1 {
		t.Fatalf("creations = %d after two ensures, want 1", creations)
	}

	claudeWebQueueConversationDelete(req, cookie, first)
	fresh, err := ensureClaudeWebConversation(t.Context(), req, cookie, req.ConnectionID)
	if err != nil || fresh == "" {
		t.Fatalf("ensure after delete = %q, %v; want a created id", fresh, err)
	}
	if fresh == first {
		t.Fatalf("ensure after delete returned the queued-for-deletion id %q", first)
	}
	if creations != 2 {
		t.Fatalf("creations = %d after delete, want 2", creations)
	}

	otherOrgReq := &Request{Ctx: t.Context(), ConnectionID: req.ConnectionID, ConnData: map[string]any{"organizationId": "org-2"}}
	otherOrg, err := ensureClaudeWebConversation(t.Context(), otherOrgReq, cookie, req.ConnectionID)
	if err != nil || otherOrg == fresh {
		t.Fatalf("ensure for another org = %q, %v; want a distinct id", otherOrg, err)
	}
	otherCookie, err := ensureClaudeWebConversation(t.Context(), req, "sessionKey=other", req.ConnectionID)
	if err != nil || otherCookie == fresh {
		t.Fatalf("ensure for another cookie = %q, %v; want a distinct id", otherCookie, err)
	}
}

// TestClaudeWebUsageEstimate checks the estimator bridge.
func TestClaudeWebUsageEstimate(t *testing.T) {
	usage := claudeWebUsage("hello", "world!")
	if usage == nil {
		t.Fatal("usage nil")
	}
	raw, _ := json.Marshal(usage)
	var parsed struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("decode usage: %v", err)
	}
	if parsed.PromptTokens == 0 || parsed.CompletionTokens == 0 || parsed.TotalTokens < parsed.PromptTokens+parsed.CompletionTokens {
		t.Errorf("usage = %s, want positive prompt/completion and a covering total", raw)
	}
}

// TestClaudeWebSessionKeyNeverLogged walks the claude_web sources and fails
// if the sessionKey value ever reaches a log or fmt call — B3's hard rule.
func TestClaudeWebSessionKeyNeverLogged(t *testing.T) {
	for _, name := range []string{
		"claude_web.go", "claude_web_cookie.go", "claude_web_transport.go",
		"claude_web_session.go", "claude_web_usage.go",
	} {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for i, line := range strings.Split(string(src), "\n") {
			lower := strings.ToLower(line)
			if strings.Contains(lower, "sessionkey") &&
				(strings.Contains(lower, "log.") || strings.Contains(lower, "fmt.print") || strings.Contains(lower, "fmt.sprintf")) {
				// fmt.Sprintf is allowed ONLY when the line does not interpolate the
				// cookie value — this gate is deliberately strict: any sessionKey
				// mention inside a log/print/format call fails.
				t.Errorf("%s:%d: sessionKey appears in a log/print/format call: %s", name, i+1, strings.TrimSpace(line))
			}
		}
	}
}
