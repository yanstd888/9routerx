// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"9routerx/proxy/internal/db"
)

// statusline tests pin the B5 status JSON endpoint contract: default OFF (404),
// ON serves a well-formed JSON shape. Auth is NOT re-tested here — the route
// mounts inside the RequireDashboardSessionAuth group, whose refusal behavior
// the middleware package already pins (dashboard_auth_test.go).

// setStatuslineEnabled writes the B5 toggle through the real settings path so
// the handler reads it the way production does.
func setStatuslineEnabled(t *testing.T, repo *db.Repo, on bool) {
	t.Helper()
	if err := repo.UpdateSettingsRaw(map[string]any{"statuslineEnabled": on}); err != nil {
		t.Fatalf("set statuslineEnabled: %v", err)
	}
}

// TestStatuslineDisabledByDefault pins default OFF: with the setting unset the
// endpoint answers 404 — an operator who never turned it on gets no new route.
func TestStatuslineDisabledByDefault(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	rec := doJSON(t, router, http.MethodGet, "/api/statusline", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("statusline with setting off = %d, want 404 (default OFF)", rec.Code)
	}
}

// TestStatuslineEnabledServesJSONShape turns the knob on and asserts the JSON
// shape: totals plus per-provider and per-model breakdowns. The route is
// read-only and aggregates today's usageHistory, so it must never mutate state.
func TestStatuslineEnabledServesJSONShape(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)
	setStatuslineEnabled(t, repo, true)

	// Seed one day of usage so the aggregates have something real to fold. The
	// timestamp is derived from today so the local-midnight cutoff always
	// includes it regardless of when the test runs.
	today := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	if _, err := repo.RawDB().Exec(
		`INSERT INTO usageHistory (timestamp, provider, model, apiKey, promptTokens, completionTokens, cost, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		today, "claude", "claude-sonnet", "masked-key-1", 100, 50, 0.25, "success",
	); err != nil {
		t.Fatalf("seed usage: %v", err)
	}

	rec := doJSON(t, router, http.MethodGet, "/api/statusline", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("statusline ON = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, key := range []string{"totals", "byProvider", "byModel", "generatedAt"} {
		if !strings.Contains(body, key) {
			t.Errorf("status JSON missing %q: %s", key, body)
		}
	}
	// The seeded request must surface in the totals.
	for _, field := range []string{`"requests":1`, `"promptTokens":100`, `"completionTokens":50`} {
		if !strings.Contains(body, field) {
			t.Errorf("status JSON missing %s: %s", field, body)
		}
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
}

// TestStatuslineSettingRoundTrips pins the settings-DB toggle reads back through
// the repo path, and defaults to false so an existing install keeps the endpoint
// off until an operator opts in.
func TestStatuslineSettingRoundTrips(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()

	s, err := repo.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if s == nil || s.StatuslineEnabled {
		t.Fatalf("fresh install StatuslineEnabled = %+v, want false", s)
	}

	setStatuslineEnabled(t, repo, true)
	s, err = repo.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings after write: %v", err)
	}
	if s == nil || !s.StatuslineEnabled {
		t.Fatalf("after opt-in StatuslineEnabled = %+v, want true", s)
	}
}
