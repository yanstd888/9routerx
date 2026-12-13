// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"9routerx/proxy/internal/auth"
	"9routerx/proxy/internal/db"
)

func setupA2ATestRepo(t *testing.T) *db.Repo {
	t.Helper()
	dir := t.TempDir()
	conn, err := db.OpenDatabase(filepath.Join(dir, "a2a.sqlite"))
	if err != nil {
		t.Fatalf("OpenDatabase: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := db.EnsureCoreSchema(conn); err != nil {
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	return db.NewRepo(conn)
}

// newTestServer builds a server with the flag forced off so every test opts
// into the mode it exercises, and stops the sweeper on cleanup.
func newTestServer(t *testing.T, repo *db.Repo, token string) *Server {
	t.Helper()
	SetEnabled(false)
	s := &Server{repo: repo, token: token, tasks: NewTaskManager(DefaultTaskTTL)}
	t.Cleanup(s.Close)
	return s
}

func postRPC(s *Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/a2a", strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.ServeJSONRPC(rec, req)
	return rec
}

func postRPCHeader(s *Server, body string, header func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/a2a", strings.NewReader(body))
	if header != nil {
		header(req)
	}
	rec := httptest.NewRecorder()
	s.ServeJSONRPC(rec, req)
	return rec
}

func postRPCAuthorized(s *Server, body string) *httptest.ResponseRecorder {
	return postRPCHeader(s, body, func(r *http.Request) {
		r.Header.Set("Authorization", "Bearer audit-test-a2a-token")
	})
}

func TestAgentCardShape(t *testing.T) {
	s := newTestServer(t, setupA2ATestRepo(t), "")

	req := httptest.NewRequest(http.MethodGet, "/.well-known/agent.json", nil)
	rec := httptest.NewRecorder()
	s.ServeAgentCard(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var card agentCard
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if card.Name != "9RouterX" {
		t.Errorf("name = %q, want 9RouterX", card.Name)
	}
	if card.Description == "" {
		t.Error("description empty")
	}
	if card.Version == "" {
		t.Error("version empty")
	}
	if card.URL == "" || !strings.HasSuffix(card.URL, "/api/a2a") {
		t.Errorf("url = %q, want /api/a2a suffix", card.URL)
	}
	schemes, ok := card.Authentication["schemes"].([]any)
	if !ok || len(schemes) != 1 || schemes[0] != "bearer" {
		t.Errorf("authentication.schemes = %v, want [bearer]", card.Authentication["schemes"])
	}
	if len(card.Skills) != 6 {
		t.Fatalf("skills count = %d, want 6", len(card.Skills))
	}
	want := []string{"list-keys", "health-check", "list-models", "list-combos", "usage-report", "resilience-status"}
	got := make([]string, 0, len(card.Skills))
	for _, skill := range card.Skills {
		got = append(got, skill.ID)
	}
	for i, id := range want {
		if got[i] != id {
			t.Errorf("skill[%d] = %q, want %q", i, got[i], id)
		}
	}
}

// TestDisabledMode covers the whole surface with the flag off: every JSON-RPC
// method refuses with 503 and -32000, status reports disabled, and the agent
// card stays public.
func TestDisabledMode(t *testing.T) {
	s := newTestServer(t, setupA2ATestRepo(t), "")
	SetEnabled(false)

	params := `{"skill":"list-keys","messages":[{"role":"user","content":"hi"}]}`
	tests := []struct {
		name   string
		method string
		params string
	}{
		{"message/send", "message/send", params},
		{"message/stream", "message/stream", params},
		{"tasks/get", "tasks/get", `{"taskId":"x"}`},
		{"tasks/list", "tasks/list", `{}`},
		{"tasks/cancel", "tasks/cancel", `{"taskId":"x"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, tt.method, tt.params)
			rec := postRPC(s, body)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
			}
			var resp rpcResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if resp.Error == nil || resp.Error.Code != errDisabled {
				t.Errorf("error = %+v, want code %d", resp.Error, errDisabled)
			}
		})
	}

	t.Run("status reports disabled", func(t *testing.T) {
		rec := httptest.NewRecorder()
		s.ServeStatus(rec, httptest.NewRequest(http.MethodGet, "/api/a2a/status", nil))
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out["status"] != "disabled" || out["online"] != false {
			t.Errorf("status = %v, online = %v, want disabled/false", out["status"], out["online"])
		}
	})

	t.Run("agent card still served", func(t *testing.T) {
		rec := httptest.NewRecorder()
		s.ServeAgentCard(rec, httptest.NewRequest(http.MethodGet, "/.well-known/agent.json", nil))
		if rec.Code != http.StatusOK {
			t.Errorf("card status = %d, want 200", rec.Code)
		}
	})
}

// TestAuth covers configured bearer auth and enabled fail-closed behavior.
func TestAuth(t *testing.T) {
	repo := setupA2ATestRepo(t)
	SetEnabled(true)

	body := `{"jsonrpc":"2.0","id":1,"method":"tasks/list","params":{}}`
	tests := []struct {
		name     string
		token    string
		header   func(*http.Request)
		wantCode int
	}{
		{"no token refused", "tok-1", nil, http.StatusUnauthorized},
		{"wrong token refused", "tok-1", func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }, http.StatusUnauthorized},
		{"bearer accepted", "tok-1", func(r *http.Request) { r.Header.Set("Authorization", "Bearer tok-1") }, http.StatusOK},
		{"bearer scheme case-insensitive", "tok-1", func(r *http.Request) { r.Header.Set("Authorization", "bearer tok-1") }, http.StatusOK},
		{"x-a2a-token accepted", "tok-1", func(r *http.Request) { r.Header.Set("X-A2A-Token", "tok-1") }, http.StatusOK},
		{"no configured token refused", "", nil, http.StatusUnauthorized},
		{"unconfigured token refuses bearer", "", func(r *http.Request) { r.Header.Set("Authorization", "Bearer audit-test-a2a-token") }, http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestServer(t, repo, tt.token)
			SetEnabled(true)
			rec := postRPCHeader(s, body, tt.header)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantCode, rec.Body.String())
			}
			if tt.token == "" && !strings.Contains(rec.Body.String(), "A2A token not configured") {
				t.Fatal("missing unconfigured-token diagnostic")
			}
		})
	}
}

// TestBearerGuessingLocksOut pins that failed A2A token comparisons share the
// dashboard login bucket: without it a weak ROUTERX_A2A_TOKEN could be guessed
// online without limit while /api/auth/login stops after five failures.
func TestBearerGuessingLocksOut(t *testing.T) {
	repo := setupA2ATestRepo(t)
	s := newTestServer(t, repo, "tok-1")
	SetEnabled(true)
	auth.ResetLoginLimiter()
	t.Cleanup(auth.ResetLoginLimiter)

	body := `{"jsonrpc":"2.0","id":1,"method":"tasks/list","params":{}}`
	ip := auth.LoginClientIP(httptest.NewRequest(http.MethodPost, "/api/a2a", nil))

	for i := 0; i < 5; i++ {
		rec := postRPCHeader(s, body, func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") })
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i+1, rec.Code)
		}
	}
	if locked, _ := auth.LoginLocked(ip); !locked {
		t.Fatalf("five wrong bearer tokens did not lock the client bucket")
	}

	// While locked, even the right token must be refused.
	rec := postRPCHeader(s, body, func(r *http.Request) { r.Header.Set("Authorization", "Bearer tok-1") })
	if rec.Code == http.StatusOK {
		t.Fatalf("the correct token was accepted while the client bucket was locked")
	}
}

func TestEnabledWithoutTokenRequiresAuth(t *testing.T) {
	s := newTestServer(t, setupA2ATestRepo(t), "")
	SetEnabled(true)
	rec := httptest.NewRecorder()
	s.ServeStatus(rec, httptest.NewRequest(http.MethodGet, "/api/a2a/status", nil))
	var status map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status["authRequired"] != true {
		t.Fatal("enabled A2A must not advertise unauthenticated access")
	}
	for _, header := range []func(*http.Request){
		nil,
		func(r *http.Request) { r.Header.Set("Authorization", "Bearer audit-test-presented") },
		func(r *http.Request) { r.Header.Set("X-A2A-Token", "audit-test-presented") },
	} {
		rec := postRPCHeader(s, `{"jsonrpc":"2.0","id":1,"method":"tasks/list","params":{}}`, header)
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Fatalf("unconfigured token response = %d, want Bearer 401", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "A2A token not configured") {
			t.Fatal("missing token configuration error")
		}
	}
}

// TestMessageSendListKeys runs one skill end-to-end: a seeded key comes back as
// a data artifact without its raw secret.
func TestMessageSendListKeys(t *testing.T) {
	repo := setupA2ATestRepo(t)
	if err := repo.CreateApiKey("k-a2a", "sk-a2a-secret-value", "a2a test key", ""); err != nil {
		t.Fatalf("CreateApiKey: %v", err)
	}
	s := newTestServer(t, repo, "audit-test-a2a-token")
	SetEnabled(true)

	body := `{"jsonrpc":"2.0","id":"1","method":"message/send","params":{"skill":"list-keys","messages":[{"role":"user","content":"list keys"}]}}`
	rec := postRPCAuthorized(s, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}

	var resp rpcResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("error: %+v", resp.Error)
	}
	result, ok := resp.Result.(map[string]any)
	if !ok {
		t.Fatalf("result not a map: %T", resp.Result)
	}
	task, _ := result["task"].(map[string]any)
	if task == nil || task["state"] != StateCompleted {
		t.Errorf("task = %v, want state %q", task, StateCompleted)
	}
	artifacts, ok := result["artifacts"].([]any)
	if !ok || len(artifacts) != 1 {
		t.Fatalf("artifacts = %v, want one entry", result["artifacts"])
	}
	artifact, _ := artifacts[0].(map[string]any)
	data, _ := artifact["data"].(map[string]any)
	keys, _ := data["keys"].([]any)
	if len(keys) != 1 {
		t.Fatalf("keys = %v, want the seeded key", data["keys"])
	}
	key, _ := keys[0].(map[string]any)
	if key["id"] != "k-a2a" {
		t.Errorf("key id = %v, want k-a2a", key["id"])
	}
	if strings.Contains(rec.Body.String(), "sk-a2a-secret-value") {
		t.Error("raw key secret leaked in response")
	}
}

func TestMessageStreamSSE(t *testing.T) {
	repo := setupA2ATestRepo(t)
	if err := repo.CreateApiKey("k-a2a", "sk-a2a-secret-value", "a2a test key", ""); err != nil {
		t.Fatalf("CreateApiKey: %v", err)
	}
	s := newTestServer(t, repo, "audit-test-a2a-token")
	SetEnabled(true)

	body := `{"jsonrpc":"2.0","id":7,"method":"message/stream","params":{"skill":"list-keys","messages":[{"role":"user","content":"list keys"}]}}`
	rec := postRPCAuthorized(s, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("content-type = %q, want text/event-stream", ct)
	}

	out := rec.Body.String()
	events := strings.Count(out, "data: ")
	if events != 2 {
		t.Errorf("event count = %d, want 2 (status + final):\n%s", events, out)
	}
	if !strings.Contains(out, `"state":"working"`) {
		t.Errorf("missing working status event:\n%s", out)
	}
	if !strings.Contains(out, `"state":"completed"`) {
		t.Errorf("missing completed final event:\n%s", out)
	}
	if !strings.Contains(out, `"result"`) {
		t.Errorf("final event missing result:\n%s", out)
	}
	if strings.Contains(out, "sk-a2a-secret-value") {
		t.Error("raw key secret leaked in stream")
	}
}

func TestTasksLifecycle(t *testing.T) {
	repo := setupA2ATestRepo(t)
	s := newTestServer(t, repo, "audit-test-a2a-token")
	SetEnabled(true)

	send := `{"jsonrpc":"2.0","id":1,"method":"message/send","params":{"skill":"health-check","messages":[{"role":"user","content":"hi"}]}}`
	rec := postRPCAuthorized(s, send)
	if rec.Code != http.StatusOK {
		t.Fatalf("send status = %d: %s", rec.Code, rec.Body.String())
	}
	var sendResp rpcResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &sendResp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	result := sendResp.Result.(map[string]any)
	task := result["task"].(map[string]any)
	taskID, _ := task["id"].(string)
	if taskID == "" {
		t.Fatalf("task id empty: %v", task)
	}

	tests := []struct {
		name       string
		method     string
		params     string
		wantErr    int
		checkState string
	}{
		{"tasks/get found", "tasks/get", `{"taskId":"` + taskID + `"}`, 0, StateCompleted},
		{"tasks/get unknown", "tasks/get", `{"taskId":"nope"}`, errInvalidParams, ""},
		{"tasks/list", "tasks/list", `{}`, 0, ""},
		{"tasks/cancel terminal is no-op", "tasks/cancel", `{"taskId":"` + taskID + `"}`, 0, StateCompleted},
		{"tasks/cancel unknown", "tasks/cancel", `{"taskId":"nope"}`, errInvalidParams, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":%q,"params":%s}`, tt.method, tt.params)
			rec := postRPCAuthorized(s, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			var resp rpcResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if tt.wantErr != 0 {
				if resp.Error == nil || resp.Error.Code != tt.wantErr {
					t.Errorf("error = %+v, want code %d", resp.Error, tt.wantErr)
				}
				return
			}
			if resp.Error != nil {
				t.Fatalf("unexpected error: %+v", resp.Error)
			}
			out := resp.Result.(map[string]any)
			if tt.method == "tasks/list" {
				tasks, _ := out["tasks"].([]any)
				if len(tasks) == 0 {
					t.Errorf("tasks list empty: %v", out)
				}
				if total, _ := out["total"].(float64); int(total) < len(tasks) {
					t.Errorf("total = %v < returned %d", out["total"], len(tasks))
				}
				return
			}
			got := out["task"].(map[string]any)
			if tt.checkState != "" && got["state"] != tt.checkState {
				t.Errorf("task state = %v, want %q", got["state"], tt.checkState)
			}
		})
	}
}

func TestUnknownMethod(t *testing.T) {
	s := newTestServer(t, setupA2ATestRepo(t), "audit-test-a2a-token")
	SetEnabled(true)

	rec := postRPCAuthorized(s, `{"jsonrpc":"2.0","id":1,"method":"bogus","params":{}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var resp rpcResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != errMethodNotFound {
		t.Errorf("error = %+v, want %d", resp.Error, errMethodNotFound)
	}
}

// TestTaskManagerSweep pins the TTL rule at the manager level: terminal tasks
// leave after one TTL, in-flight tasks stay queryable.
func TestTaskManagerSweep(t *testing.T) {
	m := NewTaskManager(DefaultTaskTTL)
	defer m.Close()

	done := m.Create("list-keys")
	m.Complete(done.ID, nil, nil)
	working := m.Create("list-keys")
	m.Transition(working.ID, StateWorking)

	now := time.Now().UTC()
	if dropped := m.Sweep(now); dropped != 0 {
		t.Errorf("fresh terminal task swept early: dropped %d", dropped)
	}
	if _, ok := m.Get(working.ID); !ok {
		t.Error("working task lost")
	}

	dropped := m.Sweep(now.Add(DefaultTaskTTL + time.Minute))
	if dropped != 1 {
		t.Errorf("dropped = %d, want 1", dropped)
	}
	if _, ok := m.Get(done.ID); ok {
		t.Error("terminal task survived its TTL")
	}
	if _, ok := m.Get(working.ID); !ok {
		t.Error("non-terminal task swept")
	}
}

// failingResponseWriter accepts the header but fails the first body write, as
// a connection closed by the client does.
type failingResponseWriter struct{ header http.Header }

func (w *failingResponseWriter) Header() http.Header       { return w.header }
func (w *failingResponseWriter) WriteHeader(int)           {}
func (w *failingResponseWriter) Write([]byte) (int, error) { return 0, errors.New("client gone") }
func (w *failingResponseWriter) Flush()                    {}

// TestStreamMessageEarlyExitIsSweepable pins that every early return of
// streamMessage leaves the task terminal, so the TTL sweep can drop it. A
// disconnected client used to leave a working task in the map forever.
func TestStreamMessageEarlyExitIsSweepable(t *testing.T) {
	s := newTestServer(t, setupA2ATestRepo(t), "audit-test-a2a-token")
	params := sendParams{Skill: "list-keys", Messages: []a2aMessage{{Role: "user", Content: "hi"}}}

	t.Run("first write fails", func(t *testing.T) {
		w := &failingResponseWriter{header: http.Header{}}
		r := httptest.NewRequest(http.MethodPost, "/api/a2a", nil)
		s.streamMessage(w, r, json.RawMessage(`1`), params)
	})

	t.Run("context already done", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r := httptest.NewRequest(http.MethodPost, "/api/a2a", nil).WithContext(ctx)
		s.streamMessage(httptest.NewRecorder(), r, json.RawMessage(`1`), params)
	})

	if got := s.tasks.Count(); got != 2 {
		t.Fatalf("tasks held = %d, want 2 (one per stream)", got)
	}
	if dropped := s.tasks.Sweep(time.Now().Add(DefaultTaskTTL + time.Minute)); dropped != 2 {
		t.Fatalf("swept %d tasks after the TTL, want 2: an abandoned stream left a task in a non-terminal state", dropped)
	}
}

// TestTaskManagerListLargeMapScales pins that List stays sub-quadratic on a
// large map. The insertion sort it used to run copies the whole Task struct per
// shift, so this many tasks took many seconds; sort.Slice takes milliseconds.
// The threshold is a generous margin, not a benchmark.
func TestTaskManagerListLargeMapScales(t *testing.T) {
	m := NewTaskManager(DefaultTaskTTL)
	defer m.Close()

	const n = 60000
	for i := 0; i < n; i++ {
		m.Create("list-keys")
	}

	start := time.Now()
	got := m.List(defaultListLimit)
	elapsed := time.Since(start)
	if len(got) != defaultListLimit {
		t.Fatalf("len(List) = %d, want %d", len(got), defaultListLimit)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("List over %d tasks took %v; the sort is quadratic", n, elapsed)
	}
}

// TestCancelNonTerminal pins the cancel path on a task its handler still owns.
func TestCancelNonTerminal(t *testing.T) {
	m := NewTaskManager(DefaultTaskTTL)
	defer m.Close()

	task := m.Create("list-keys")
	canceled, ok := m.Cancel(task.ID)
	if !ok || canceled.State != StateCanceled {
		t.Errorf("cancel = %q, ok = %v, want canceled", canceled.State, ok)
	}
	again, _ := m.Cancel(task.ID)
	if again.State != StateCanceled {
		t.Errorf("second cancel state = %q, want canceled (idempotent)", again.State)
	}
}

// TestAgentCardURLUsesConfiguredPublicURL pins the card's endpoint to the
// operator-configured origin. Host and X-Forwarded-Proto are caller-controlled,
// and the card is publicly cacheable, so a poisoned copy could point
// discovering agents at an attacker origin (F-2a86cfd5f7).
func TestAgentCardURLUsesConfiguredPublicURL(t *testing.T) {
	t.Setenv("ROUTERX_A2A_PUBLIC_URL", "https://gw.example.com")
	s := NewServer(setupA2ATestRepo(t))
	t.Cleanup(s.Close)

	req := httptest.NewRequest(http.MethodGet, "/.well-known/agent.json", nil)
	req.Host = "attacker.example"
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	s.ServeAgentCard(rec, req)

	var card agentCard
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if card.URL != "https://gw.example.com/api/a2a" {
		t.Errorf("url = %q, want the configured public URL", card.URL)
	}
}

// TestAgentCardURLIgnoresForwardedProto pins that, with no configured public
// URL, a forwarded scheme from an untrusted peer is not believed.
func TestAgentCardURLIgnoresForwardedProto(t *testing.T) {
	t.Setenv("ROUTERX_A2A_PUBLIC_URL", "")
	s := NewServer(setupA2ATestRepo(t))
	t.Cleanup(s.Close)

	req := httptest.NewRequest(http.MethodGet, "/.well-known/agent.json", nil)
	req.Host = "gw.example.com"
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	s.ServeAgentCard(rec, req)

	var card agentCard
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if card.URL != "http://gw.example.com/api/a2a" {
		t.Errorf("url = %q, want the connection's own scheme", card.URL)
	}
}
