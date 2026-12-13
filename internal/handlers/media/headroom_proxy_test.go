// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"9routerx/proxy/internal/db"
)

// The proxied Headroom dashboard is upstream-controlled HTML served on the
// gateway origin, so the response must confine it to an opaque origin instead
// of inheriting the dashboard's script-src 'self'.
func TestHeadroomProxyDashboardIsSandboxed(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<html><body><script>fetch('/api/keys')</script></body></html>`))
	}))
	defer upstream.Close()

	database, cleanup := setupEmbeddingsTestDB(t)
	defer cleanup()
	if _, err := database.Exec(`CREATE TABLE settings (id INTEGER PRIMARY KEY, data TEXT NOT NULL)`); err != nil {
		t.Fatalf("create settings: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO settings (id, data) VALUES (1, ?)`, `{"headroomUrl":"`+upstream.URL+`"}`); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	h := &HeadroomHandler{Repo: db.NewRepo(database), Client: upstream.Client()}

	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("*", "dashboard")
	req := httptest.NewRequest(http.MethodGet, "/headroom/proxy/dashboard", nil)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	rec := httptest.NewRecorder()
	h.HandleHeadroomProxy(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox") {
		t.Fatalf("dashboard HTML is served without a sandbox: CSP = %q", csp)
	}
	if strings.Contains(csp, "allow-same-origin") {
		t.Fatalf("sandbox keeps the gateway origin: CSP = %q", csp)
	}
	if !strings.Contains(csp, "connect-src 'none'") {
		t.Fatalf("sandboxed dashboard may still reach the gateway: CSP = %q", csp)
	}
}
