// 9RouterX — fork audit pin: the requireApiKey setting is only a tunnel
// precondition (dashboard/tunnel.go tunnelSafetyGate); the engine group is
// always behind RequireApiKey (handlers/router.go), so the setting being
// off or absent must never open the engine to keyless requests.
package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
)

func TestRequireApiKeySettingDoesNotOpenEngine(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	handler := RequireApiKey(repo)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for _, tc := range []struct {
		name    string
		setting map[string]any
	}{
		{"absent", map[string]any{}},
		{"false", map[string]any{"requireApiKey": false}},
		{"true", map[string]any{"requireApiKey": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.setting) > 0 {
				if err := repo.UpdateSettingsRaw(tc.setting); err != nil {
					t.Fatalf("seed setting: %v", err)
				}
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("keyless request = %d, want 401 (requireApiKey setting must not open the engine)", rec.Code)
			}
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			req.Header.Set("Authorization", "Bearer valid-token")
			rec = httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("valid key = %d, want 200", rec.Code)
			}
		})
	}
}
