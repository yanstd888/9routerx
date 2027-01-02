// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/proxy"
)

// postTestConnectionBody is postTestConnection with an explicit JSON body,
// for the opt-in chat probe flag.
func postTestConnectionBody(t *testing.T, repo *db.Repo, id, body string) (int, map[string]any) {
	t.Helper()
	router := setupTestRouter(repo)
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(http.MethodPost, "/api/providers/"+id+"/test", nil)
	} else {
		req = httptest.NewRequest(http.MethodPost, "/api/providers/"+id+"/test", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// chatProbeCapture records what the stubbed probe dialed.
type chatProbeCapture struct {
	urls     []string
	chatBody []byte
}

func (c *chatProbeCapture) chatCalls() int {
	n := 0
	for _, u := range c.urls {
		if strings.Contains(u, ":generateContent") {
			n++
		}
	}
	return n
}

// stubCloudCodeProbeDo answers loadCodeAssist (auth) and generateContent
// (chat) separately, recording every URL and the chat body so a test can
// prove the chat lane was — or was not — exercised, and with what envelope.
func stubCloudCodeProbeDo(t *testing.T, loadBody string, chatStatus int, chatBody string) *chatProbeCapture {
	t.Helper()
	capture := &chatProbeCapture{}
	original := connectionProbeDo
	t.Cleanup(func() { connectionProbeDo = original })
	connectionProbeDo = func(_ context.Context, _ *http.Client, _ string, rawURL string, _ map[string]string, body []byte) (int, []byte, error) {
		capture.urls = append(capture.urls, rawURL)
		switch {
		case strings.Contains(rawURL, ":loadCodeAssist"):
			return http.StatusOK, []byte(loadBody), nil
		case strings.Contains(rawURL, ":generateContent"):
			capture.chatBody = append([]byte(nil), body...)
			return chatStatus, []byte(chatBody), nil
		default:
			t.Errorf("unexpected probe URL %s", rawURL)
			return http.StatusNotFound, nil, nil
		}
	}
	return capture
}

const loadCodeAssistWithProject = `{"cloudaicompanionProject":"proj-1","currentTier":{"name":"Starter"}}`

// assertChatProbeEnvelope decodes the wrapped generation request and pins
// the numeric 1-token cap: a substring check would also pass on
// "maxOutputTokens":10 or a string "1", neither of which is the opt-in
// the operator agreed to spend.
func assertChatProbeEnvelope(t *testing.T, body []byte, wantProject, wantModel string) {
	t.Helper()
	var wrapped struct {
		Project string `json:"project"`
		Model   string `json:"model"`
		Request struct {
			GenerationConfig struct {
				MaxOutputTokens int `json:"maxOutputTokens"`
			} `json:"generationConfig"`
		} `json:"request"`
	}
	if err := json.Unmarshal(body, &wrapped); err != nil {
		t.Fatalf("chat probe body is not the wrapped envelope: %v (%s)", err, body)
	}
	if wrapped.Project != wantProject {
		t.Errorf("envelope project = %q, want %q", wrapped.Project, wantProject)
	}
	if wrapped.Model != wantModel {
		t.Errorf("envelope model = %q, want %q", wrapped.Model, wantModel)
	}
	if wrapped.Request.GenerationConfig.MaxOutputTokens != 1 {
		t.Errorf("maxOutputTokens = %d, want exactly 1", wrapped.Request.GenerationConfig.MaxOutputTokens)
	}
}

func seedAntigravityConn(t *testing.T, repo *db.Repo) {
	t.Helper()
	seedChatProbeConn(t, repo, "ag1", "antigravity", `{"accessToken":"tok","refreshToken":"ref"}`)
}

func seedChatProbeConn(t *testing.T, repo *db.Repo, id, provider, data string) {
	t.Helper()
	if err := repo.CreateProviderConnectionFull(id, provider, "oauth", "Probe", nil, data); err != nil {
		t.Fatalf("create connection: %v", err)
	}
}

// Default OFF: a plain Test Connection stays the auth probe and never
// spends a chat request.
func TestChatProbe_DefaultOffAuthOnly(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()
	seedAntigravityConn(t, repo)
	capture := stubCloudCodeProbeDo(t, loadCodeAssistWithProject, http.StatusOK, `{}`)

	status, body := postTestConnectionBody(t, repo, "ag1", "")
	if status != http.StatusOK || body["valid"] != true {
		t.Fatalf("status/body = %d %v", status, body)
	}
	if body["probeKind"] != "auth-loadCodeAssist" || body["chatTested"] != false {
		t.Errorf("probeKind/chatTested = %v/%v, want auth-loadCodeAssist/false", body["probeKind"], body["chatTested"])
	}
	if capture.chatCalls() != 0 {
		t.Errorf("default probe must not call chat, hit %v", capture.urls)
	}
	// The auth-only success is a note, not a warning: a stale lastError
	// from an earlier failure must clear, not be overwritten by the note.
	if data := readConnectionData(t, repo, "ag1"); data["lastError"] != nil || data["errorCode"] != nil {
		t.Errorf("lastError/errorCode = %v/%v, want both cleared", data["lastError"], data["errorCode"])
	}
}

// Opt-in: probeChat runs one minimal generateContent on the daily chat
// host and labels the result with the serving provider/model/host.
func TestChatProbe_OptInServes(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()
	seedAntigravityConn(t, repo)
	capture := stubCloudCodeProbeDo(t, loadCodeAssistWithProject, http.StatusOK,
		`{"response":{"modelVersion":"gemini-3.7-flash-tiered","usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":1,"totalTokenCount":3}}}`)

	status, body := postTestConnectionBody(t, repo, "ag1", `{"probeChat":true}`)
	if status != http.StatusOK || body["valid"] != true {
		t.Fatalf("status/body = %d %v", status, body)
	}
	if body["probeKind"] != "chat" || body["chatTested"] != true {
		t.Errorf("probeKind/chatTested = %v/%v, want chat/true", body["probeKind"], body["chatTested"])
	}
	if body["servingProvider"] != "antigravity" {
		t.Errorf("servingProvider = %v, want antigravity", body["servingProvider"])
	}
	if body["probeModel"] != "gemini-3.7-flash-low" {
		t.Errorf("probeModel = %v, want gemini-3.7-flash-low", body["probeModel"])
	}
	if body["probeHost"] != "daily-cloudcode-pa.googleapis.com" {
		t.Errorf("probeHost = %v, want daily-cloudcode-pa.googleapis.com", body["probeHost"])
	}
	if capture.chatCalls() != 1 {
		t.Errorf("chat calls = %d, want exactly 1 (urls %v)", capture.chatCalls(), capture.urls)
	}
	for _, u := range capture.urls {
		if strings.Contains(u, ":generateContent") && u != "https://daily-cloudcode-pa.googleapis.com/v1internal:generateContent" {
			t.Errorf("chat URL = %s, want the registry-derived daily endpoint", u)
		}
	}
	// The envelope model is the upstream id the translator maps the
	// catalogue row to; the label keeps the catalogue row.
	assertChatProbeEnvelope(t, capture.chatBody, "proj-1", "gemini-3.7-flash-tiered")
	if data := readConnectionData(t, repo, "ag1"); data["testStatus"] != "active" {
		t.Errorf("testStatus = %v, want active", data["testStatus"])
	}
}

// The incident case: auth healthy, chat 429. The opt-in probe must fail
// the connection even though loadCodeAssist passed, and scope the error
// to the probed model.
func TestChatProbe_AuthOkChat429Fails(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()
	seedAntigravityConn(t, repo)
	stubCloudCodeProbeDo(t, loadCodeAssistWithProject, http.StatusTooManyRequests,
		`{"error":{"code":429,"message":"RESOURCE_EXHAUSTED","status":"RESOURCE_EXHAUSTED"}}`)

	status, body := postTestConnectionBody(t, repo, "ag1", `{"probeChat":true}`)
	if status != http.StatusOK || body["valid"] != false {
		t.Fatalf("status/body = %d %v, want valid=false", status, body)
	}
	if body["chatTested"] != true || body["probeKind"] != "chat" {
		t.Errorf("probeKind/chatTested = %v/%v, want chat/true", body["probeKind"], body["chatTested"])
	}
	errText, _ := body["error"].(string)
	if !strings.Contains(errText, "gemini-3.7-flash-low") || !strings.Contains(errText, "429") {
		t.Errorf("error = %q, want model-scoped 429", errText)
	}
	if data := readConnectionData(t, repo, "ag1"); data["testStatus"] != "error" {
		t.Errorf("testStatus = %v, want error", data["testStatus"])
	}
}

// probeChat on a provider with no chat probe must not silently pass as a
// chat test: the auth result stands, chatTested stays false, note says so.
func TestChatProbe_UnsupportedProviderNotes(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()
	data := `{"accessToken":"tok"}`
	if err := repo.CreateProviderConnectionFull("gh1", "github", "oauth", "GH", nil, data); err != nil {
		t.Fatalf("create connection: %v", err)
	}
	stubProbeDo(t, func(_, _ string) (int, []byte) { return http.StatusOK, []byte(`{"login":"x"}`) })

	status, body := postTestConnectionBody(t, repo, "gh1", `{"probeChat":true}`)
	if status != http.StatusOK || body["valid"] != true {
		t.Fatalf("status/body = %d %v", status, body)
	}
	if body["chatTested"] != false {
		t.Errorf("chatTested = %v, want false", body["chatTested"])
	}
	note, _ := body["note"].(string)
	if !strings.Contains(note, "chat probe not supported") {
		t.Errorf("note = %q, want chat-probe-not-supported note", note)
	}
}

// An auth-only pass must clear a stale warning: the "Auth OK" note is
// noteOnly, so persistProbeResult clears lastError instead of recording
// the note as the connection's latest error.
func TestChatProbe_AuthOnlyClearsLastError(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()
	seedChatProbeConn(t, repo, "ag1", "antigravity",
		`{"accessToken":"tok","refreshToken":"ref","testStatus":"error","lastError":"old failure","lastErrorAt":"2027-01-01T00:00:00Z","errorCode":429}`)
	stubCloudCodeProbeDo(t, loadCodeAssistWithProject, http.StatusOK, `{}`)

	status, body := postTestConnectionBody(t, repo, "ag1", "")
	if status != http.StatusOK || body["valid"] != true {
		t.Fatalf("status/body = %d %v", status, body)
	}
	if note, _ := body["note"].(string); !strings.Contains(note, "Auth OK via loadCodeAssist") {
		t.Errorf("note = %q, want the auth-only note", note)
	}
	data := readConnectionData(t, repo, "ag1")
	if data["testStatus"] != "active" {
		t.Errorf("testStatus = %v, want active", data["testStatus"])
	}
	if data["lastError"] != nil || data["lastErrorAt"] != nil || data["errorCode"] != nil {
		t.Errorf("lastError/lastErrorAt/errorCode = %v/%v/%v, want all cleared",
			data["lastError"], data["lastErrorAt"], data["errorCode"])
	}
}

// gemini-cli has its own catalogue: the probe model is its flash row, not
// Antigravity's, and the endpoint derives from its registry BaseURL
// (".../v1internal" cut at "/v1", then the probe's own suffix appended).
func TestChatProbe_GeminiCLIServes(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()
	seedChatProbeConn(t, repo, "gc1", "gemini-cli", `{"accessToken":"tok","refreshToken":"ref"}`)
	capture := stubCloudCodeProbeDo(t, loadCodeAssistWithProject, http.StatusOK,
		`{"response":{"usageMetadata":{"promptTokenCount":2,"candidatesTokenCount":1,"totalTokenCount":3}}}`)

	status, body := postTestConnectionBody(t, repo, "gc1", `{"probeChat":true}`)
	if status != http.StatusOK || body["valid"] != true {
		t.Fatalf("status/body = %d %v", status, body)
	}
	if body["servingProvider"] != "gemini-cli" || body["probeModel"] != "gemini-3-flash-preview" {
		t.Errorf("servingProvider/probeModel = %v/%v, want gemini-cli/gemini-3-flash-preview",
			body["servingProvider"], body["probeModel"])
	}
	if body["probeHost"] != "daily-cloudcode-pa.googleapis.com" {
		t.Errorf("probeHost = %v, want the resolved registry host", body["probeHost"])
	}
	if capture.chatCalls() != 1 {
		t.Fatalf("chat calls = %d, want exactly 1 (urls %v)", capture.chatCalls(), capture.urls)
	}
	for _, u := range capture.urls {
		if strings.Contains(u, ":generateContent") && u != "https://daily-cloudcode-pa.googleapis.com/v1internal:generateContent" {
			t.Errorf("chat URL = %s, want the derived endpoint without a doubled version segment", u)
		}
	}
	assertChatProbeEnvelope(t, capture.chatBody, "proj-1", "gemini-3-flash-preview")
}

// The endpoint is derived, never fixed: a connection baseUrl override
// (top-level wins over providerSpecificData) moves both the dialed URL
// and the probeHost label.
func TestChatProbeTargetDerivesEndpoint(t *testing.T) {
	tests := []struct {
		name     string
		provider string
		data     connectionProbeData
		model    string
		url      string
		host     string
	}{
		{
			name: "antigravity registry", provider: "antigravity",
			model: "gemini-3.7-flash-low",
			url:   "https://daily-cloudcode-pa.googleapis.com/v1internal:generateContent",
			host:  "daily-cloudcode-pa.googleapis.com",
		},
		{
			name: "gemini-cli registry cuts v1internal", provider: "gemini-cli",
			model: "gemini-3-flash-preview",
			url:   "https://daily-cloudcode-pa.googleapis.com/v1internal:generateContent",
			host:  "daily-cloudcode-pa.googleapis.com",
		},
		{
			name: "top-level override wins", provider: "antigravity",
			data: connectionProbeData{
				BaseURL:              "https://probe.example.com/v1",
				ProviderSpecificData: map[string]any{"baseUrl": "https://psd.example.com"},
			},
			model: "gemini-3.7-flash-low",
			url:   "https://probe.example.com/v1internal:generateContent",
			host:  "probe.example.com",
		},
		{
			name: "psd override", provider: "gemini-cli",
			data: connectionProbeData{
				ProviderSpecificData: map[string]any{"baseUrl": "https://psd.example.com/v1internal/"},
			},
			model: "gemini-3-flash-preview",
			url:   "https://psd.example.com/v1internal:generateContent",
			host:  "psd.example.com",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model, targetURL, host := chatProbeTarget(tt.provider, tt.data)
			if model != tt.model || targetURL != tt.url || host != tt.host {
				t.Errorf("chatProbeTarget = %q %q %q, want %q %q %q",
					model, targetURL, host, tt.model, tt.url, tt.host)
			}
		})
	}
}

// Project resolution: stored top-level first, then the loadCodeAssist
// discovery; providerSpecificData.projectId is never consulted.
func TestChatProbeProjectIDOrder(t *testing.T) {
	tests := []struct {
		name    string
		attempt oauthProbeAttempt
		data    connectionProbeData
		want    string
	}{
		{
			name:    "stored beats discovered and psd",
			attempt: oauthProbeAttempt{projectID: "discovered"},
			data: connectionProbeData{
				ProjectID:            "stored",
				ProviderSpecificData: map[string]any{"projectId": "psd"},
			},
			want: "stored",
		},
		{
			name:    "discovered beats psd",
			attempt: oauthProbeAttempt{projectID: "discovered"},
			data:    connectionProbeData{ProviderSpecificData: map[string]any{"projectId": "psd"}},
			want:    "discovered",
		},
		{
			name: "psd alone is no project",
			data: connectionProbeData{ProviderSpecificData: map[string]any{"projectId": "psd"}},
			want: "",
		},
		{name: "nothing known", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := chatProbeProjectID(tt.attempt, tt.data); got != tt.want {
				t.Errorf("chatProbeProjectID = %q, want %q", got, tt.want)
			}
		})
	}
}

// Integration of the same order: the envelope carries the stored project
// even when loadCodeAssist discovers a different one.
func TestChatProbe_StoredProjectWins(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()
	seedChatProbeConn(t, repo, "ag1", "antigravity",
		`{"accessToken":"tok","refreshToken":"ref","projectId":"stored-proj","providerSpecificData":{"projectId":"psd-proj"}}`)
	capture := stubCloudCodeProbeDo(t, loadCodeAssistWithProject, http.StatusOK, `{"response":{}}`)

	status, body := postTestConnectionBody(t, repo, "ag1", `{"probeChat":true}`)
	if status != http.StatusOK || body["valid"] != true {
		t.Fatalf("status/body = %d %v", status, body)
	}
	assertChatProbeEnvelope(t, capture.chatBody, "stored-proj", "gemini-3.7-flash-tiered")
}

// No stored project and none discovered (a psd copy does not count): the
// probe fails as its own kind, spends no generation, and never reads as
// an auth failure — auth passed.
func TestChatProbe_NoProjectFailsAsOwnKind(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()
	seedChatProbeConn(t, repo, "ag1", "antigravity",
		`{"accessToken":"tok","refreshToken":"ref","providerSpecificData":{"projectId":"psd-proj"}}`)
	capture := stubCloudCodeProbeDo(t, `{"currentTier":{"name":"Starter"}}`, http.StatusOK, `{"response":{}}`)

	status, body := postTestConnectionBody(t, repo, "ag1", `{"probeChat":true}`)
	if status != http.StatusOK || body["valid"] != false {
		t.Fatalf("status/body = %d %v, want valid=false", status, body)
	}
	if body["probeKind"] != "auth-loadCodeAssist-no-project" || body["chatTested"] != false {
		t.Errorf("probeKind/chatTested = %v/%v, want auth-loadCodeAssist-no-project/false",
			body["probeKind"], body["chatTested"])
	}
	if capture.chatCalls() != 0 {
		t.Errorf("no-project probe must not spend a generation, hit %v", capture.urls)
	}
}

// The generation never replays direct: a proxy refusal on the primary
// client surfaces after exactly one primary dial and zero direct dials,
// even though connectionProbeDo's ambient fallback would replay a plain
// probe. Nil clients and nil Transports resolve instead of panicking.
func TestChatProbe_NeverReplaysDirect(t *testing.T) {
	origDirect := directProbeClient
	t.Cleanup(func() { directProbeClient = origDirect })
	var primaryCalls, directCalls int32
	directProbeClient = &http.Client{Transport: probeStubTransport{calls: &directCalls}}
	client := &http.Client{Transport: probeStubTransport{
		err: errors.New("proxy connect failed"), calls: &primaryCalls,
	}}

	out := probeCloudCodeChat(context.Background(), client, "antigravity", "tok", "proj-1",
		connectionProbeData{}, false, nil)
	if out.valid {
		t.Fatalf("probeCloudCodeChat = %+v, want failure", out)
	}
	if got := atomic.LoadInt32(&primaryCalls); got != 1 {
		t.Errorf("primary dials = %d, want exactly 1", got)
	}
	if got := atomic.LoadInt32(&directCalls); got != 0 {
		t.Errorf("direct dials = %d, want 0 (no direct replay of a generation)", got)
	}

	for name, in := range map[string]*http.Client{"nil client": nil, "nil transport": {}} {
		resolved := chatProbeClient(in)
		if resolved == nil || resolved.Transport == nil {
			t.Errorf("%s: resolved client/transport = %v, want both non-nil", name, resolved)
		}
		if !proxy.ForbidsDirectReplay(resolved) {
			t.Errorf("%s: resolved client must forbid direct replay", name)
		}
	}
}

// A soft-success warning must not swallow the not-supported note: grok-cli
// 402 (credits exhausted) with probeChat answers valid, chatTested false,
// and both facts in the note and in lastError.
func TestChatProbe_UnsupportedNoteAppendsToWarning(t *testing.T) {
	repo, cleanup := setupProbeTestDB(t)
	defer cleanup()
	seedChatProbeConn(t, repo, "grok1", "grok-cli", `{"accessToken":"tok"}`)
	stubProbeDo(t, func(_, _ string) (int, []byte) {
		return http.StatusPaymentRequired, []byte(`{"error":"spending limit"}`)
	})

	status, body := postTestConnectionBody(t, repo, "grok1", `{"probeChat":true}`)
	if status != http.StatusOK || body["valid"] != true {
		t.Fatalf("status/body = %d %v, want valid=true (soft success)", status, body)
	}
	if body["chatTested"] != false {
		t.Errorf("chatTested = %v, want false", body["chatTested"])
	}
	note, _ := body["note"].(string)
	if !strings.Contains(note, "credits are exhausted") ||
		!strings.Contains(note, "chat probe not supported for provider grok-cli") {
		t.Errorf("note = %q, want warning plus not-supported note", note)
	}
	if data := readConnectionData(t, repo, "grok1"); data["lastError"] != note {
		t.Errorf("lastError = %v, want the combined warning %q", data["lastError"], note)
	}
}
