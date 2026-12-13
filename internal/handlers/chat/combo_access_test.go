// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"context"
	"database/sql"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"9routerx/proxy/internal/db"
	"9routerx/proxy/internal/middleware"
	"9routerx/proxy/internal/models"
)

// comboAccessRequest builds the request HandleChatCompletions sees behind
// RequireApiKey: the seeded key "1" is on the context so the model gate reads
// its allowlist.
func comboAccessRequest(model string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/chat/completions",
		strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}],"stream":false}`))
	return req.WithContext(context.WithValue(req.Context(), middleware.ApiKeyContextKey, &models.APIKey{ID: "1"}))
}

// seedComboAccessFixture inserts one combo whose first seat is served by
// firstURL and whose second seat is served by secondURL. The second seat is the
// model the policy under test forbids.
func seedComboAccessFixture(t *testing.T, database *sql.DB, repo *db.Repo, firstURL, secondURL string) {
	t.Helper()
	database.Exec(`DELETE FROM providerConnections`)
	database.Exec(`DELETE FROM combos`)
	firstData, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": firstURL})
	database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES ('conn-o', 'openai', 'apikey', 'o', 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(firstData))
	secondData, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": secondURL})
	database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES ('conn-d', 'deepseek', 'apikey', 'd', 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(secondData))
	seats, _ := json.Marshal([]string{"openai/gpt-4o", "deepseek/deepseek-chat"})
	database.Exec(`INSERT INTO combos (id, name, kind, models, createdAt, updatedAt) VALUES ('c-access', 'smart-mix', 'fallback', ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(seats))
	_ = repo.SetComboStrategy("smart-mix", db.ComboStrategy{Strategy: "fallback"})
}

// TestComboSeatRespectsKeyPolicy is the red test for the per-seat bypass: a
// deny entry must be evaluated against every combo seat, not just the
// requested id, so the denied seat is never dispatched.
func TestComboSeatRespectsKeyPolicy(t *testing.T) {
	var secondHits int32
	firstServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte(`{"error":{"message":"first seat unavailable"}}`))
	}))
	defer firstServer.Close()
	secondServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&secondHits, 1)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"denied seat answered"}}]}`))
	}))
	defer secondServer.Close()

	database, cleanup := setupChatTestDB(t)
	t.Cleanup(cleanup)
	repo := db.NewRepo(database)
	seedComboAccessFixture(t, database, repo, firstServer.URL, secondServer.URL)
	// Deny-only policy: the combo name and the first seat stay allowed, the
	// second seat is denied. A per-seat check must drop it.
	if err := repo.SetAllowedModels("1", []string{"!deepseek/deepseek-chat"}); err != nil {
		t.Fatalf("SetAllowedModels: %v", err)
	}

	h := NewChatHandler(repo)
	rec := httptest.NewRecorder()
	h.HandleChatCompletions(rec, comboAccessRequest("smart-mix"))

	if got := atomic.LoadInt32(&secondHits); got != 0 {
		t.Fatalf("denied combo seat was dispatched %d time(s); body: %s", got, rec.Body.String())
	}
}

// TestComboMatchesOnlyItsName is the red test for the first-seat match: a key
// allowed one model must not reach a combo it cannot list just because the
// combo's first seat is that model.
func TestComboMatchesOnlyItsName(t *testing.T) {
	seatServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("combo was dispatched for a key whose allowlist names only its first seat")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"should not happen"}}]}`))
	}))
	defer seatServer.Close()

	database, cleanup := setupChatTestDB(t)
	t.Cleanup(cleanup)
	repo := db.NewRepo(database)
	seedComboAccessFixture(t, database, repo, seatServer.URL, seatServer.URL)
	if err := repo.SetAllowedModels("1", []string{"openai/gpt-4o"}); err != nil {
		t.Fatalf("SetAllowedModels: %v", err)
	}

	h := NewChatHandler(repo)
	rec := httptest.NewRecorder()
	h.HandleChatCompletions(rec, comboAccessRequest("smart-mix"))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (combo name is not in the allowlist); body: %s", rec.Code, rec.Body.String())
	}
}
