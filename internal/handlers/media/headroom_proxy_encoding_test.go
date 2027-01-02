// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package media

import (
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/yanstd888/9routerx/internal/db"
)

// A compressed dashboard HTML must be decompressed before it is rewritten:
// rewriting gzip bytes is a no-op, and the copied Content-Encoding would then
// tell the client to decode HTML that was never rewritten.
func TestHeadroomProxyRewritesCompressedDashboardHTML(t *testing.T) {
	const page = `<html><body><script>fetch('/stats')</script></body></html>`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		_, _ = gz.Write([]byte(page))
		_ = gz.Close()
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
	// A client preference the transport cannot decompress: forwarded, it
	// suppresses the transport's own gzip negotiation.
	req.Header.Set("Accept-Encoding", "br")
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	rec := httptest.NewRecorder()
	h.HandleHeadroomProxy(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if enc := rec.Header().Get("Content-Encoding"); enc != "" {
		t.Fatalf("rewritten HTML still carries Content-Encoding %q", enc)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `fetch('/api/headroom/proxy/stats`) {
		t.Fatalf("dashboard fetch was not rewritten: body = %q", body)
	}
	if !strings.Contains(body, "<html>") {
		t.Fatalf("body is not plain HTML: %q", body)
	}
}
