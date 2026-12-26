// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yanstd888/9routerx/internal/auth"
	"github.com/yanstd888/9routerx/internal/db"

	"github.com/go-chi/chi/v5"
)

// TestSetupServerRouter_AvailableModelsIsDashboardScoped pins the route the
// providers overview summary calls. It sits under /api/models, where the
// engine-key group also mounts a `/api/models/*` lookup route: if the static
// dashboard route ever loses precedence, a session-cookie request falls into
// RequireApiKey and answers 401. The SPA treats a 401 as an expired session, so
// that regression logs the operator out instead of showing a number.
func TestSetupServerRouter_AvailableModelsIsDashboardScoped(t *testing.T) {
	t.Setenv("JWT_SECRET", "models-available-router-test-secret")
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	r := chi.NewRouter()
	SetupServerRouter(r, repo, nil)

	token, err := auth.Sign("models-available-router-test-secret", time.Now())
	if err != nil {
		t.Fatalf("sign session token: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/models/available", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/models/available with a dashboard session = %d, want 200: %s",
			rec.Code, rec.Body.String())
	}
	var body struct {
		Count       int    `json:"count"`
		Connections int    `json:"connections"`
		Mode        string `json:"mode"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal response: %v\n%s", err, rec.Body.String())
	}
	if body.Mode != "connected" {
		t.Fatalf("mode = %q, want connected", body.Mode)
	}
}
