// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"9routerx/proxy/internal/db"
	"9routerx/proxy/internal/keikey"
)

// mintToken creates one live token through the repo and returns its
// plaintext, exercising the same primitives a mint request would.
func mintToken(t *testing.T, repo *db.Repo, plaintext, scope string) {
	t.Helper()
	hash, err := keikey.Hash(plaintext)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if err := repo.CreateDashboardToken(context.Background(), "dtok_"+plaintext[len(plaintext)-6:], "test", hash, keikey.LookupHash(plaintext), scope); err != nil {
		t.Fatalf("create: %v", err)
	}
}

// TestWriteScopeCannotReadBrowserCredentials pins that the routes answering
// with a provider credential taken from a signed-in browser are admin-only.
// The write scope is documented to cover the management API but not the
// surfaces that hand out secrets; /api/keys and export-keys already refuse it,
// and import-chrome, browser-login and renew-deepseek answer with the same
// class of material: cookies and localStorage tokens reusable at the provider.
func TestWriteScopeCannotReadBrowserCredentials(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	plainWrite := "9rdt_browser_write0"
	plainAdmin := "9rdt_browser_admin0"
	mintToken(t, repo, plainWrite, "write")
	mintToken(t, repo, plainAdmin, "admin")

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	gate := RequireDashboardAuth(repo)
	run := func(token, path string) int {
		InvalidateDashboardTokenCache()
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set(DashboardAccessTokenHeader, token)
		rec := httptest.NewRecorder()
		gate(handler).ServeHTTP(rec, req)
		return rec.Code
	}

	paths := []string{
		"/api/providers/gemini-web/import-chrome",
		"/api/providers/gemini-web/browser-login",
		"/api/providers/deepseek-web/import-chrome",
		"/api/providers/deepseek-web/browser-login",
		"/api/providers/grok-web/browser-login",
		"/api/providers/grok-web/import-chrome",
		"/api/connections/conn-1/renew-deepseek",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			if code := run(plainWrite, path); code != http.StatusForbidden {
				t.Errorf("write token on %s = %d, want 403: the route hands out provider credentials", path, code)
			}
			if code := run(plainAdmin, path); code != http.StatusOK {
				t.Errorf("admin token on %s = %d, want 200", path, code)
			}
		})
	}
}

// TestAccessTokenScopeMatrix pins the route/method rules each scope obeys.
func TestAccessTokenScopeMatrix(t *testing.T) {
	cases := []struct {
		scope  string
		method string
		path   string
		want   bool
	}{
		{"admin", http.MethodGet, "/api/keys", true},
		{"admin", http.MethodPost, "/api/shutdown", true},
		{"admin", http.MethodGet, "/api/settings/database", true},
		{"write", http.MethodPost, "/api/keys", true},
		{"write", http.MethodGet, "/api/combos", true},
		{"write", http.MethodPost, "/api/shutdown", false},
		{"write", http.MethodGet, "/api/settings/database", false},
		{"write", http.MethodGet, "/api/providers/x/export-keys", false},
		{"read", http.MethodGet, "/api/combos", true},
		{"read", http.MethodGet, "/api/burn-rate", true},
		{"read", http.MethodPost, "/api/keys", false},
		{"read", http.MethodPut, "/api/combos/x", false},
		{"read", http.MethodDelete, "/api/keys/x", false},
		{"read", http.MethodGet, "/api/keys", false},
		{"read", http.MethodGet, "/api/shutdown", false},
		{"nonsense", http.MethodGet, "/api/keys", false},
		// The auto-backup actions can retarget the remote destination and push
		// the whole export to it, then restore or delete snapshots: admin only.
		{"write", http.MethodPost, "/api/settings/auto-backup", false},
		{"write", http.MethodPatch, "/api/settings/auto-backup", false},
		{"read", http.MethodGet, "/api/settings/auto-backup", false},
		{"admin", http.MethodPost, "/api/settings/auto-backup", true},
		// A proxy pool URL can embed proxy credentials.
		{"read", http.MethodGet, "/api/proxy-pools", false},
		{"write", http.MethodGet, "/api/proxy-pools", false},
		{"admin", http.MethodGet, "/api/proxy-pools", true},
	}
	for _, tc := range cases {
		if got := AccessTokenScopeAllows(tc.scope, tc.method, tc.path); got != tc.want {
			t.Errorf("scope=%s %s %s = %v, want %v", tc.scope, tc.method, tc.path, got, tc.want)
		}
	}
}

// TestAccessTokenGateFailClosed proves the gate never degrades a presented
// token to the anonymous path: unknown tokens answer 401 and stop, valid
// tokens pass only within scope, and out-of-scope writes are refused before
// any handler runs.
func TestAccessTokenGateFailClosed(t *testing.T) {
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	plainWrite := "9rdt_gate_write000"
	plainRead := "9rdt_gate_read0000"
	mintToken(t, repo, plainWrite, "write")
	mintToken(t, repo, plainRead, "read")

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("served"))
	})
	gate := RequireDashboardAuth(repo)

	run := func(token, method, path string) int {
		InvalidateDashboardTokenCache()
		req := httptest.NewRequest(method, path, nil)
		if token != "" {
			req.Header.Set(DashboardAccessTokenHeader, token)
		}
		rec := httptest.NewRecorder()
		gate(handler).ServeHTTP(rec, req)
		return rec.Code
	}

	// A valid write token serves the management write it is scoped for.
	if code := run(plainWrite, http.MethodPost, "/api/keys"); code != http.StatusOK {
		t.Errorf("write token on /api/keys: %d, want 200", code)
	}
	// The same token is refused on the destructive surface before any handler.
	if code := run(plainWrite, http.MethodPost, "/api/shutdown"); code != http.StatusForbidden {
		t.Errorf("write token on /api/shutdown: %d, want 403", code)
	}
	// The read token is fail-closed on writes even on routes it can read.
	if code := run(plainRead, http.MethodGet, "/api/combos"); code != http.StatusOK {
		t.Errorf("read token on GET /api/combos: %d, want 200", code)
	}
	if code := run(plainRead, http.MethodDelete, "/api/cache"); code != http.StatusForbidden {
		t.Errorf("read token on DELETE: %d, want 403", code)
	}
	// An unknown token must not ride the no-login path: it answers 401 and
	// stops, whatever requireLogin says.
	if code := run("9rdt_gate_unknown", http.MethodGet, "/api/keys"); code != http.StatusUnauthorized {
		t.Errorf("unknown token: %d, want 401", code)
	}
}

// TestReadScopeCannotControlOAuthProxy pins the OAuth loopback control GETs to
// a write scope: start/stop-proxy bind or release a listener and register the
// caller's state, so they are not observability a read token may perform
// (X-80b196896f).
func TestReadScopeCannotControlOAuthProxy(t *testing.T) {
	paths := []string{
		"/api/oauth/openference/start-proxy",
		"/api/oauth/openference/stop-proxy",
		"/api/oauth/codex/start-proxy",
		"/api/oauth/codex/stop-proxy",
	}
	for _, path := range paths {
		if AccessTokenScopeAllows("read", http.MethodGet, path) {
			t.Errorf("read scope may GET %s, which binds or releases a loopback listener", path)
		}
		if !AccessTokenScopeAllows("write", http.MethodGet, path) {
			t.Errorf("write scope may not GET %s", path)
		}
	}
}
