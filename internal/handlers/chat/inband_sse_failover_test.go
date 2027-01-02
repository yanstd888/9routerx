// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package chat

import (
	"database/sql"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

const (
	inbandErrorSSE = `data: {"error":{"message":"Upstream connection lost","type":"upstream_error"}}` + "\n\n"
	healthySSE     = `data: {"choices":[{"index":0,"delta":{"content":"streamed answer"}}]}` + "\n\n" +
		`data: [DONE]` + "\n\n"
)

// TestChatCompletions_InbandSSEErrorFallsOver covers both provider lanes: a
// provider backed by a registered executor (deepseek/groq) and a plain
// OpenAI-compatible provider (anymodel). When priority 1 answers HTTP 200 with
// an in-band error frame before any content, nothing is committed and the same
// request is served by priority 2.
func TestChatCompletions_InbandSSEErrorFallsOver(t *testing.T) {
	cases := []struct {
		name         string
		sickProvider string
		wellProvider string
		sickModel    string
		wellModel    string
	}{
		{
			name:         "executor provider",
			sickProvider: "deepseek",
			wellProvider: "groq",
			sickModel:    "deepseek-chat",
			wellModel:    "llama-3.3-70b-versatile",
		},
		{
			name:         "openai-compatible provider",
			sickProvider: "anymodel",
			wellProvider: "anymodel",
			sickModel:    "deepseek/deepseek-v4-flash",
			wellModel:    "deepseek/deepseek-v4-flash",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sickHits := new(atomic.Int64)
			sick := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				sickHits.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(inbandErrorSSE))
			}))
			defer sick.Close()

			wellHits := new(atomic.Int64)
			well := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				wellHits.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(healthySSE))
			}))
			defer well.Close()

			database, cleanup := setupChatTestDB(t)
			defer cleanup()
			seedProviderConnections(t, database,
				connSeed{"conn-sick", tc.sickProvider, sick.URL},
				connSeed{"conn-well", tc.wellProvider, well.URL},
			)
			models, _ := json.Marshal([]string{
				tc.sickProvider + "/" + tc.sickModel,
				tc.wellProvider + "/" + tc.wellModel,
			})
			if _, err := database.Exec(`INSERT INTO combos (id, name, models, createdAt, updatedAt) VALUES
				(?, ?, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
				"combo-inband", "free", string(models)); err != nil {
				t.Fatal(err)
			}

			rec := httptest.NewRecorder()
			NewChatHandler(db.NewRepo(database)).HandleChatCompletions(rec,
				httptest.NewRequest("POST", "/chat/completions",
					strings.NewReader(`{"model":"free","messages":[{"role":"user","content":"hello"}],"stream":true}`)))

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if strings.Contains(body, "Upstream connection lost") || strings.Contains(body, "upstream_error") {
				t.Errorf("in-band upstream error relayed to client: %q", body)
			}
			if !strings.Contains(body, `"content":"streamed answer"`) {
				t.Errorf("missing fallback answer in body: %q", body)
			}
			if got := sickHits.Load(); got != 1 {
				t.Errorf("priority 1 upstream hits = %d, want 1", got)
			}
			if got := wellHits.Load(); got != 1 {
				t.Errorf("priority 2 upstream hits = %d, want 1", got)
			}
		})
	}
}

// TestChatCompletions_NormalStreamUnchanged pins that the in-band error guard
// does not alter a healthy stream: bytes are relayed verbatim and the second
// combo entry is never hit.
func TestChatCompletions_NormalStreamUnchanged(t *testing.T) {
	wellHits := new(atomic.Int64)
	well := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		wellHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(healthySSE))
	}))
	defer well.Close()

	backupHits := new(atomic.Int64)
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		backupHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(healthySSE))
	}))
	defer backup.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	seedProviderConnections(t, database,
		connSeed{"conn-well", "deepseek", well.URL},
		connSeed{"conn-backup", "groq", backup.URL},
	)
	models, _ := json.Marshal([]string{
		"deepseek/deepseek-chat",
		"groq/llama-3.3-70b-versatile",
	})
	if _, err := database.Exec(`INSERT INTO combos (id, name, models, createdAt, updatedAt) VALUES
		(?, ?, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		"combo-normal", "free", string(models)); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	NewChatHandler(db.NewRepo(database)).HandleChatCompletions(rec,
		httptest.NewRequest("POST", "/chat/completions",
			strings.NewReader(`{"model":"free","messages":[{"role":"user","content":"hello"}],"stream":true}`)))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	want := `data: {"choices":[{"index":0,"delta":{"content":"streamed answer"}}]}` + "\n\n" +
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n" +
		`data: [DONE]` + "\n\n"
	if got := rec.Body.String(); got != want {
		t.Errorf("stream body changed\n got: %q\nwant: %q", got, want)
	}
	if got := wellHits.Load(); got != 1 {
		t.Errorf("priority 1 upstream hits = %d, want 1", got)
	}
	if got := backupHits.Load(); got != 0 {
		t.Errorf("priority 2 upstream hits = %d, want 0", got)
	}
}

type connSeed struct {
	id       string
	provider string
	baseURL  string
}

// seedProviderConnections replaces the fixture's provider connections with
// the given upstreams so each test controls which provider hits which server.
func seedProviderConnections(t *testing.T, database *sql.DB, seeds ...connSeed) {
	t.Helper()
	if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
		t.Fatal(err)
	}
	for _, seed := range seeds {
		data, _ := json.Marshal(map[string]any{"apiKey": "sk-mock", "baseUrl": seed.baseURL})
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
			(?, ?, 'apikey', ?, 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
			seed.id, seed.provider, seed.id, string(data)); err != nil {
			t.Fatal(err)
		}
	}
}
