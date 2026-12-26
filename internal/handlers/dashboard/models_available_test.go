// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yanstd888/9routerx/internal/handlers/chat"
)

type availableModelsResponse struct {
	Count       int    `json:"count"`
	Connections int    `json:"connections"`
	Mode        string `json:"mode"`
}

func getAvailableModels(t *testing.T, router http.Handler) availableModelsResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/models/available", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/models/available = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got availableModelsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v\n%s", err, rec.Body.String())
	}
	return got
}

// TestAvailableModelsReportsConnectedCatalog pins the dashboard summary to the
// same connection-scoped list the engine route answers for ?connected=1. The
// dashboard used to call GET /api/models?connected=1 directly, which sits in
// the engine-key group: the SPA has only a session cookie, so the call answered
// 401 and the client's unauthorized handler bounced the operator to login the
// moment the providers overview opened.
func TestAvailableModelsReportsConnectedCatalog(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	expected := chat.NewChatHandler(repo, nil).
		BuildModelsListResult(context.Background(), chat.ListModeConnected)
	if len(expected.Models) == 0 {
		t.Fatal("fixture: the connected catalog must include the registry's noAuth models")
	}

	fresh := getAvailableModels(t, router)
	if fresh.Count != len(expected.Models) {
		t.Fatalf("fresh count = %d, want %d", fresh.Count, len(expected.Models))
	}
	if fresh.Connections != expected.Connections {
		t.Fatalf("fresh connections = %d, want %d", fresh.Connections, expected.Connections)
	}
	if fresh.Mode != "connected" {
		t.Fatalf("mode = %q, want connected", fresh.Mode)
	}

	// Seeding a connection widens the callable list beyond the noAuth baseline.
	seedConnection(t, repo.RawDB(), "claude")
	seeded := getAvailableModels(t, router)
	if seeded.Count <= fresh.Count {
		t.Fatalf("count after connecting a provider = %d, want more than the noAuth baseline %d",
			seeded.Count, fresh.Count)
	}
	if seeded.Connections != 1 {
		t.Fatalf("connections after seeding one provider = %d, want 1", seeded.Connections)
	}
}
