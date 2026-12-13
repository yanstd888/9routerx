// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"9routerx/proxy/internal/auth"
	"9routerx/proxy/internal/db"
)

// TestSetupServerRouter_CatalogSyncIsAdminOnly pins that the catalog-sync
// read and trigger are operator surfaces. They used to be registered inside
// the RequireApiKey group, so any inference key could rewrite the process-wide
// model catalog and read its sync state; they now sit with the other
// control-plane routes behind RequireAdminAuth.
func TestSetupServerRouter_CatalogSyncIsAdminOnly(t *testing.T) {
	t.Setenv("JWT_SECRET", "router-test-secret")

	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	r := chi.NewRouter()
	SetupServerRouter(r, repo, nil)

	if _, err := database.Exec(`INSERT INTO apiKeys (id, key, name, isActive, createdAt) VALUES ('catalog-test', 'catalog-test-key', 'test', 1, '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("seed key: %v", err)
	}
	keyReq := httptest.NewRequest(http.MethodGet, "/api/models/catalog-sync", nil)
	keyReq.Header.Set("Authorization", "Bearer catalog-test-key")
	keyRec := httptest.NewRecorder()
	r.ServeHTTP(keyRec, keyReq)
	if keyRec.Code != http.StatusForbidden {
		t.Fatalf("client API key catalog-sync status = %d, want 403: %s", keyRec.Code, keyRec.Body.String())
	}

	token, err := auth.Sign("router-test-secret", time.Now())
	if err != nil {
		t.Fatalf("sign session token: %v", err)
	}
	sess := httptest.NewRequest(http.MethodGet, "/api/models/catalog-sync", nil)
	sess.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	sessRec := httptest.NewRecorder()
	r.ServeHTTP(sessRec, sess)
	if sessRec.Code != http.StatusOK {
		t.Fatalf("admin session catalog-sync status = %d, want 200: %s", sessRec.Code, sessRec.Body.String())
	}
}
