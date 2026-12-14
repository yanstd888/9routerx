//go:build integration

// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package integration

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Disabled, cooling and model-locked accounts must not spend a turn. Counting
// them as recently used also changes where they rejoin the next cycle.
func TestDefaultAccountRotationSkipsUnavailable(t *testing.T) {
	env := newEnv(t)
	up := env.NewUpstream(t, chatCompletionResponder())
	for i, id := range strings.Split("abcdefghijk", "") {
		env.AddConnectionWithPriority(t, id, "deepseek", id, up, "sk-"+id, i+1)
	}
	if err := env.Repo.SetConnectionStatus("a", false); err != nil {
		t.Fatal(err)
	}
	if err := env.Repo.LockConnectionRateLimit("b", time.Now().Add(time.Hour), 1, 429, "cooling"); err != nil {
		t.Fatal(err)
	}
	if err := env.Repo.LockConnectionModel("c", "demo", 3600, 1); err != nil {
		t.Fatal(err)
	}
	for i, id := range "dddddeeeeefffffggggghhhhhiiiiijjjjjkkkkkd" {
		res := env.Post(t, "/v1/chat/completions", ChatBody("ds/demo", false))
		if res.Status != http.StatusOK || up.Count() != i+1 {
			t.Fatalf("request %d: status %d, calls %d, body %s", i+1, res.Status, up.Count(), truncate(res.Body))
		}
		if got := up.Last(t).Header.Get("Authorization"); got != "Bearer sk-"+string(id) {
			t.Fatalf("request %d used %q, want account %c", i+1, got, id)
		}
	}
	for _, id := range []string{"a", "b", "c"} {
		conn, err := env.Repo.GetProviderConnectionByID(id)
		if err != nil || conn == nil {
			t.Fatalf("read %s: %v", id, err)
		}
		if conn.LastUsedAt != nil {
			t.Errorf("unavailable account %s spent a rotation turn at %s", id, *conn.LastUsedAt)
		}
	}
	if err := env.Repo.ClearConnectionRateLimit("b"); err != nil {
		t.Fatalf("restore cooling account: %v", err)
	}
	if err := env.Repo.UnlockConnectionModel("c", "demo"); err != nil {
		t.Fatalf("unlock model: %v", err)
	}
	for i, want := range []string{"d", "d", "d", "d", "b"} {
		rejoined := env.Post(t, "/v1/chat/completions", ChatBody("ds/demo", false))
		if rejoined.Status != http.StatusOK {
			t.Fatalf("request after accounts recover returned %d, want 200: %s", rejoined.Status, truncate(rejoined.Body))
		}
		if got := up.Last(t).Header.Get("Authorization"); got != "Bearer sk-"+want {
			t.Errorf("recovery request %d used %q, want account %s", i+1, got, want)
		}
	}
}

// If the other account returns mid-window, finish that window. The sixth
// request with just one available account starts a fresh window on it.
func TestDefaultAccountRotationOneAvailable(t *testing.T) {
	for _, tc := range []struct {
		name, provider, want string
		recoverAfter         int
		disabled             bool
	}{
		{"chat cooldown", "deepseek", "bbbbba", 3, false},
		{"chat disabled", "deepseek", "bbbbba", 3, true},
		{"custom disabled", "openai-compatible-chat-test", "bbbbba", 3, true},
		{"embeddings cooldown", "openai", "bbbbbbbbbba", 7, false},
		{"embeddings disabled", "openai", "bbbbbbbbbba", 7, true},
		{"custom embeddings disabled", "openai-compatible-embedding-test", "bbbbbbbbbba", 7, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t)
			prefix := tc.provider
			if strings.HasPrefix(tc.provider, "openai-compatible-") {
				if _, err := env.Repo.CreateProviderNode(tc.provider, "openai-compatible", "Custom",
					`{"prefix":"custom","apiType":"openai-compatible"}`); err != nil {
					t.Fatal(err)
				}
				prefix = "custom"
			}
			path, body := "/v1/chat/completions", ChatBody(prefix+"/demo", false)
			respond := chatCompletionResponder()
			if tc.provider == "openai" || tc.provider == "openai-compatible-embedding-test" {
				path, body = "/v1/embeddings", map[string]any{"model": prefix + "/demo", "input": "hello"}
				respond = JSONResponder(http.StatusOK, `{"object":"list","data":[]}`)
			}
			up := env.NewUpstream(t, respond)
			env.AddConnectionWithPriority(t, "a", tc.provider, "A", up, "sk-a", 1)
			env.AddConnectionWithPriority(t, "b", tc.provider, "B", up, "sk-b", 2)
			if tc.disabled {
				if err := env.Repo.SetConnectionStatus("a", false); err != nil {
					t.Fatal(err)
				}
			} else if err := env.Repo.LockConnectionRateLimit("a", time.Now().Add(time.Hour), 1, 429, "cooling"); err != nil {
				t.Fatal(err)
			}
			for i, want := range tc.want {
				if i == tc.recoverAfter {
					if err := env.Repo.SetConnectionStatus("a", true); err != nil {
						t.Fatal(err)
					}
					if err := env.Repo.ClearConnectionRateLimit("a"); err != nil {
						t.Fatal(err)
					}
				}
				res := env.Post(t, path, body)
				if res.Status != http.StatusOK || up.Count() != i+1 {
					t.Fatalf("request %d: status %d, calls %d, body %s", i+1, res.Status, up.Count(), truncate(res.Body))
				}
				if got := up.Last(t).Header.Get("Authorization"); got != "Bearer sk-"+string(want) {
					t.Fatalf("request %d used %q, want account %c", i+1, got, want)
				}
			}
		})
	}
}

func TestDefaultAccountRotationCountsSuccessfulRetry(t *testing.T) {
	env := newEnv(t)
	respond := chatCompletionResponder()
	var attempted atomic.Bool
	up := env.NewUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		if !attempted.Swap(true) {
			JSONResponder(http.StatusTooManyRequests, `{"error":{"message":"rate limit reached"}}`)(w, r)
			return
		}
		respond(w, r)
	})
	env.AddConnectionWithPriority(t, "a", "deepseek", "A", up, "sk-a", 1)
	env.AddConnectionWithPriority(t, "b", "deepseek", "B", up, "sk-b", 2)
	for i, want := range "bbbbba" {
		if i == 1 {
			if err := env.Repo.ResetConnectionHealthState("a"); err != nil {
				t.Fatal(err)
			}
		}
		res := env.Post(t, "/v1/chat/completions", ChatBody("ds/demo", false))
		if res.Status != http.StatusOK || up.Count() != i+2 {
			t.Fatalf("request %d: status %d, calls %d, body %s", i+1, res.Status, up.Count(), truncate(res.Body))
		}
		if got := up.Last(t).Header.Get("Authorization"); got != "Bearer sk-"+string(want) {
			t.Fatalf("request %d used %q, want account %c", i+1, got, want)
		}
	}
}

func TestDefaultAccountRotationRespectsModelAssignment(t *testing.T) {
	env := newEnv(t)
	up := env.NewUpstream(t, chatCompletionResponder())
	for i, id := range []string{"a", "b", "c"} {
		env.AddConnectionWithPriority(t, id, "deepseek", id, up, "sk-"+id, i+1)
	}
	for _, id := range []string{"b", "c"} {
		res := env.Put(t, "/api/connections/"+id, map[string]any{"assignedModel": "demo"})
		if res.Status != http.StatusOK {
			t.Fatalf("assign model to %s: %d: %s", id, res.Status, truncate(res.Body))
		}
	}
	res := env.Do(t, http.MethodPatch, "/api/settings", map[string]any{
		"providerStrategies": map[string]any{"deepseek": map[string]any{"strictModelAssignment": true}},
	})
	if res.Status != http.StatusOK {
		t.Fatalf("save strict assignment: %d: %s", res.Status, truncate(res.Body))
	}
	res = env.Post(t, "/v1/chat/completions", ChatBody("ds/demo", false))
	if res.Status != http.StatusOK || up.Last(t).Header.Get("Authorization") != "Bearer sk-b" {
		t.Fatalf("wanted the first assigned account, got %d: %s", res.Status, truncate(res.Body))
	}
	conn, err := env.Repo.GetProviderConnectionByID("a")
	if err != nil || conn == nil {
		t.Fatalf("read unassigned account: %v", err)
	}
	if conn.LastUsedAt != nil {
		t.Error("unassigned account spent a rotation turn")
	}
}

// Dashboard settings are persisted in SQLite and keyed by provider. A read
// after each independent write must recover the exact strategy and sticky
// value, including the two separate controls on a no-auth provider.
func TestProviderRotationSettingsPersistAndStayIsolated(t *testing.T) {
	env := newEnv(t)
	for _, patch := range []map[string]any{
		{"providerStrategies": map[string]any{
			"deepseek": map[string]any{"fallbackStrategy": "round-robin", "stickyLimit": 5, "stickyRoundRobinLimit": 5},
		}},
		{"providerStrategies": map[string]any{
			"groq": map[string]any{"fallbackStrategy": "random", "stickyRoundRobinLimit": 2},
		}},
		{"providerStrategies": map[string]any{
			"opencode": map[string]any{"fallbackStrategy": "fill-first", "rotateStrategy": "random"},
		}},
	} {
		if response := env.Do(t, http.MethodPatch, "/api/settings", patch); response.Status != http.StatusOK {
			t.Fatalf("PATCH /api/settings = %d: %s", response.Status, truncate(response.Body))
		}
	}
	type savedStrategy struct {
		Fallback   string `json:"fallbackStrategy"`
		Sticky     int    `json:"stickyLimit"`
		Profile    int    `json:"stickyRoundRobinLimit"`
		PoolRotate string `json:"rotateStrategy"`
	}
	var loaded struct {
		Strategies map[string]savedStrategy `json:"providerStrategies"`
	}
	reload := func() {
		t.Helper()
		response := env.Get(t, "/api/settings")
		if response.Status != http.StatusOK {
			t.Fatalf("GET /api/settings = %d: %s", response.Status, truncate(response.Body))
		}
		loaded.Strategies = nil
		response.Decode(t, &loaded)
	}
	reload()
	want := map[string]savedStrategy{
		"deepseek": {Fallback: "round-robin", Sticky: 5, Profile: 5},
		"groq":     {Fallback: "random", Profile: 2},
		"opencode": {Fallback: "fill-first", PoolRotate: "random"},
	}
	for provider, expected := range want {
		if got := loaded.Strategies[provider]; got != expected {
			t.Errorf("provider %s after settings reload = %+v, want %+v", provider, got, expected)
		}
	}
	if response := env.Do(t, http.MethodPatch, "/api/settings", map[string]any{
		"providerStrategies": map[string]any{
			"deepseek": map[string]any{
				"fallbackStrategy": "fill-first", "stickyLimit": nil, "stickyRoundRobinLimit": nil,
			},
		},
	}); response.Status != http.StatusOK {
		t.Fatalf("disable DeepSeek rotation: %d: %s", response.Status, truncate(response.Body))
	}
	reload()
	if got, expected := loaded.Strategies["deepseek"], (savedStrategy{Fallback: "fill-first"}); got != expected {
		t.Errorf("DeepSeek OFF did not persist: %+v", got)
	}
	if got := loaded.Strategies["groq"].Fallback; got != "random" {
		t.Errorf("disabling DeepSeek changed Groq strategy to %q, want random", got)
	}
	if got := loaded.Strategies["opencode"].PoolRotate; got != "random" {
		t.Errorf("disabling DeepSeek changed OpenCode pool strategy to %q, want random", got)
	}
}
