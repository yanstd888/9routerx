// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package media

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yanstd888/9routerx/internal/db"
	"github.com/yanstd888/9routerx/internal/handlerutil"
	"github.com/yanstd888/9routerx/internal/proxy"
)

// A probe of an opencode free-tier systemone model (kind=systemone, e.g.
// `oc/jev-1.13-free`) must reach the inference gate with the full OpenCode
// 2.x CLI fingerprint the chat lane builds via BuildOpenCodeHeaders. The live
// gate refuses 403 when x-opencode-session-id, x-session-affinity and
// x-session-id disagree with x-opencode-session
// (internal/integration/opencode_zen_gate_simulation_test.go:72-85), and the
// media lane used to send only the first one — so the probe answered 403
// FreeTierError on a model that was healthy.
func TestForwardSystemoneOpencodeSendsFullSessionFingerprint(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = map[string]string{}
		for _, k := range []string{
			"x-opencode-session", "x-opencode-session-id",
			"x-session-affinity", "x-session-id",
			"b3", "traceparent", "x-opencode-project",
		} {
			got[k] = r.Header.Get(k)
		}
		got["Authorization"] = r.Header.Get("Authorization")
		got["User-Agent"] = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true,"answers":{}}`))
	}))
	defer srv.Close()

	sqlDB, cleanup := setupEmbeddingsTestDB(t)
	defer cleanup()
	repo := db.NewRepo(sqlDB)

	// An active opencode connection pointing at our mock; the dashboard
	// resolves `oc/...` to `opencode` and picks this connection for the probe.
	data := `{"apiKey":"public","baseUrl":"` + srv.URL + `/chat/completions"}`
	if err := repo.CreateProviderConnectionFull("conn-oc-test", "opencode", "apikey", "oc test", nil, data); err != nil {
		t.Fatalf("create connection: %v", err)
	}

	handler := newTestMediaHandler(repo)
	body := `{"model":"oc/jev-1.13-free","state":"Customer: I was charged twice.","questions":{"probe":{"type":"noul","instructions":"Is this a billing problem?"}}}`
	req := httptest.NewRequest(http.MethodPost, "/v1/systemone", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(handlerutil.WithProbeContext(req.Context()))
	rec := httptest.NewRecorder()

	handler.HandleSystemone(rec, req)

	if rec.Code == http.StatusNotFound {
		t.Fatalf("no opencode connection resolved; setup did not register conn-oc-test")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("probe returned %d: %s", rec.Code, rec.Body.String())
	}
	for _, k := range []string{
		"x-opencode-session", "x-opencode-session-id",
		"x-session-affinity", "x-session-id",
	} {
		if got[k] == "" {
			t.Errorf("%s: expected the session header to be set, got empty", k)
			continue
		}
		if got[k] != got["x-opencode-session"] {
			t.Errorf("%s = %q, want the same value as x-opencode-session %q (live gate refuses 403 when they disagree)", k, got[k], got["x-opencode-session"])
		}
	}
	if got["x-opencode-project"] != proxy.OpenCodeProjectID() {
		t.Errorf("x-opencode-project = %q, want the per-installation id %q (never the shared global bucket)", got["x-opencode-project"], proxy.OpenCodeProjectID())
	}
	if got["b3"] == "" {
		t.Error("b3: expected a trace id, got empty")
	}
	if got["traceparent"] == "" {
		t.Error("traceparent: expected a span id, got empty")
	}
	if got["Authorization"] != "Bearer public" {
		t.Errorf("Authorization = %q, want \"Bearer public\" for the keyless free gate", got["Authorization"])
	}
	if !strings.HasPrefix(got["User-Agent"], "opencode/") {
		t.Errorf("User-Agent = %q, want the opencode/2.x CLI shape", got["User-Agent"])
	}
}

// The free-tier gate answers 429 FreeUsageLimitError once the stable session's
// budget is spent. The chat lane rotates the session and replays once
// (forwardOpenCodeRotatingWithExpiry); the media lane used to surface the 429
// verbatim, so one exhausted session made every opencode systemone probe fail
// until the idle TTL recycled it. The probe must rotate and replay.
func TestForwardSystemoneOpencodeRotatesSessionOnUsageLimit(t *testing.T) {
	var sessions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := r.Header.Get("x-opencode-session")
		sessions = append(sessions, session)
		w.Header().Set("Content-Type", "application/json")
		if len(sessions) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"error":{"type":"FreeUsageLimitError","message":"Free usage limit reached."}}`))
			return
		}
		w.Write([]byte(`{"ok":true,"answers":{}}`))
	}))
	defer srv.Close()

	sqlDB, cleanup := setupEmbeddingsTestDB(t)
	defer cleanup()
	repo := db.NewRepo(sqlDB)
	data := `{"apiKey":"public","baseUrl":"` + srv.URL + `/chat/completions"}`
	if err := repo.CreateProviderConnectionFull("conn-oc-rotate", "opencode", "apikey", "oc rotate", nil, data); err != nil {
		t.Fatalf("create connection: %v", err)
	}

	handler := newTestMediaHandler(repo)
	body := `{"model":"oc/jev-1.13-free","state":"Customer: I was charged twice.","questions":{"probe":{"type":"noul","instructions":"Is this a billing problem?"}}}`
	req := httptest.NewRequest(http.MethodPost, "/v1/systemone", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(handlerutil.WithProbeContext(req.Context()))
	rec := httptest.NewRecorder()

	handler.HandleSystemone(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("probe returned %d after rotation: %s", rec.Code, rec.Body.String())
	}
	if len(sessions) != 2 {
		t.Fatalf("expected two upstream attempts (429 then replay), got %d: %v", len(sessions), sessions)
	}
	if sessions[0] == sessions[1] {
		t.Errorf("rotation did not mint a fresh session: both attempts used %q", sessions[0])
	}
}

// The rotated retry can fail at the transport layer (reset, DNS, proxy).
// The handler used to keep the already-closed first response and a nil err,
// so it copied that stale status/headers and streamed an empty body: the
// refusal looked like an empty upstream answer instead of a failure. A failed
// retry must surface as 502.
func TestForwardSystemoneOpencodeRotatedRetryTransportErrorReturns502(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"error":{"type":"FreeUsageLimitError","message":"Free usage limit reached."}}`))
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("response writer does not support hijacking")
			return
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		_ = conn.Close()
	}))
	defer srv.Close()

	sqlDB, cleanup := setupEmbeddingsTestDB(t)
	defer cleanup()
	repo := db.NewRepo(sqlDB)
	data := `{"apiKey":"public","baseUrl":"` + srv.URL + `/chat/completions"}`
	if err := repo.CreateProviderConnectionFull("conn-oc-retry-fail", "opencode", "apikey", "oc retry fail", nil, data); err != nil {
		t.Fatalf("create connection: %v", err)
	}

	handler := newTestMediaHandler(repo)
	body := `{"model":"oc/jev-1.13-free","state":"Customer: I was charged twice.","questions":{"probe":{"type":"noul","instructions":"Is this a billing problem?"}}}`
	req := httptest.NewRequest(http.MethodPost, "/v1/systemone", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(handlerutil.WithProbeContext(req.Context()))
	rec := httptest.NewRecorder()

	handler.HandleSystemone(rec, req)

	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected two upstream attempts (refusal then rotated retry), got %d", got)
	}
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("failed rotated retry returned %d (%q), want 502", rec.Code, rec.Body.String())
	}
}
