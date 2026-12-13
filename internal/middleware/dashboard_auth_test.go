// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"9routerx/proxy/internal/auth"
	"9routerx/proxy/internal/db"
)

func okHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }
}

func TestRequireDashboardAuth(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	gate := RequireDashboardAuth(repo)(okHandler())

	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec
	}

	// No credentials, requireLogin unset (defaults on) → rejected.
	if rec := serve(httptest.NewRequest(http.MethodGet, "/api/connections", nil)); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 without credentials, got %d", rec.Code)
	}

	// Engine keys cannot read management inventory.
	apiKeyReq := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	apiKeyReq.Header.Set("Authorization", "Bearer valid-token")
	if rec := serve(apiKeyReq); rec.Code != http.StatusForbidden {
		t.Errorf("expected engine key management access to be forbidden, got %d", rec.Code)
	}
	metadataReq := httptest.NewRequest(http.MethodGet, "/api/providers/catalog", nil)
	metadataReq.Header.Set("Authorization", "Bearer valid-token")
	if rec := serve(metadataReq); rec.Code != http.StatusOK {
		t.Errorf("expected engine key metadata read, got %d", rec.Code)
	}

	// The derived CLI token bypasses the gate; an arbitrary value must not.
	cliReq := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	cliReq.Header.Set(auth.CLITokenHeader, auth.CLIToken())
	if rec := serve(cliReq); rec.Code != http.StatusOK {
		t.Errorf("expected CLI token to pass, got %d", rec.Code)
	}
	bogusReq := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	bogusReq.Header.Set(auth.CLITokenHeader, "any-local-cli-token")
	if rec := serve(bogusReq); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected bogus CLI token to be rejected, got %d", rec.Code)
	}

	// A tampered cookie is not a session.
	badCookieReq := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	badCookieReq.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "not-a-token"})
	if rec := serve(badCookieReq); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected bad cookie to be rejected, got %d", rec.Code)
	}

	// A real signed cookie passes.
	token, err := auth.Sign(auth.Secret(), time.Now())
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	goodCookieReq := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
	goodCookieReq.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	if rec := serve(goodCookieReq); rec.Code != http.StatusOK {
		t.Errorf("expected signed cookie to pass, got %d", rec.Code)
	}

	// requireLogin disabled → open, no credentials needed.
	if err := repo.UpdateSettingsRaw(map[string]any{"requireLogin": false}); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	if rec := serve(httptest.NewRequest(http.MethodGet, "/api/connections", nil)); rec.Code != http.StatusOK {
		t.Errorf("expected open dashboard when requireLogin=false, got %d", rec.Code)
	}
	// Database stats is a read-only stats endpoint and must be accessible when requireLogin=false.
	if rec := serve(httptest.NewRequest(http.MethodGet, "/api/settings/database/stats", nil)); rec.Code != http.StatusOK {
		t.Errorf("expected 200 for database stats when requireLogin=false, got %d", rec.Code)
	}
	// Always-protected routes reject client API key even if key is valid.
	apiDbReq := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	apiDbReq.Header.Set("Authorization", "Bearer valid-token")
	if rec := serve(apiDbReq); rec.Code != http.StatusForbidden {
		t.Errorf("expected 403 when API key accesses always-protected route, got %d", rec.Code)
	}

	// Always-protected routes reject unauthenticated even when requireLogin=false.
	anonDbReq := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	if rec := serve(anonDbReq); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for always-protected route even when requireLogin=false, got %d", rec.Code)
	}

	// Always-protected routes pass with valid session cookie.
	cookieDbReq := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	cookieDbReq.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	if rec := serve(cookieDbReq); rec.Code != http.StatusOK {
		t.Errorf("expected 200 for always-protected route with signed cookie, got %d", rec.Code)
	}

	// Always-protected routes pass with valid CLI token.
	cliDbReq := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	cliDbReq.Header.Set(auth.CLITokenHeader, auth.CLIToken())
	if rec := serve(cliDbReq); rec.Code != http.StatusOK {
		t.Errorf("expected 200 for always-protected route with CLI token, got %d", rec.Code)
	}
}

// The three storage-maintenance actions sit on the always-protected list
// because they delete rows. On an install that does not require a login the
// dashboard has no session to present, so the gate refused every press of the
// storage card's buttons with "Unauthorized: admin session or CLI token
// required" — the operator could only prune through a curl carrying the CLI
// token. With login off they are reachable like the rest of the dashboard.
//
// With login ON the gate is unchanged: a session cookie or the CLI token, and
// never a client API key.
func TestStorageMaintenanceAdmittedWhenLoginDisabled(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	gate := RequireDashboardAuth(repo)(okHandler())

	serve := func(req *http.Request) int {
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec.Code
	}

	paths := []string{
		"/api/settings/database/prune",
		"/api/settings/database/prune-usage",
		"/api/settings/database/vacuum",
	}

	// Login off: the operator reaches the buttons.
	if err := repo.UpdateSettingsRaw(map[string]any{"requireLogin": false}); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	for _, path := range paths {
		if code := serve(httptest.NewRequest(http.MethodPost, path, nil)); code != http.StatusOK {
			t.Errorf("%s with requireLogin=false = %d, want 200: the storage card's button must work", path, code)
		}
	}

	// Login back on: the full gate applies again, and an anonymous caller is
	// refused — the exemption is scoped to the open install, not to the path.
	if err := repo.UpdateSettingsRaw(map[string]any{"requireLogin": true}); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	for _, path := range paths {
		if code := serve(httptest.NewRequest(http.MethodPost, path, nil)); code != http.StatusUnauthorized {
			t.Errorf("%s with requireLogin=true = %d, want 401", path, code)
		}
	}

	// A client API key is not an operator credential on those routes either.
	keyReq := httptest.NewRequest(http.MethodPost, "/api/settings/database/prune-usage", nil)
	keyReq.Header.Set("Authorization", "Bearer valid-token")
	if code := serve(keyReq); code != http.StatusForbidden {
		t.Errorf("client API key on prune-usage = %d, want 403", code)
	}
}

// The backup download hands out the whole database, keys included, so it is
// NOT part of the storage-maintenance exemption: an open install must still
// need a session or the CLI token to export.
func TestBackupExportStaysGatedWhenLoginDisabled(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	gate := RequireDashboardAuth(repo)(okHandler())

	if err := repo.UpdateSettingsRaw(map[string]any{"requireLogin": false}); err != nil {
		t.Fatalf("update settings: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	rec := httptest.NewRecorder()
	gate.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous backup export with requireLogin=false = %d, want 401", rec.Code)
	}
}

func TestRequireConsoleLogAuth(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	gate := RequireConsoleLogAuth(repo)(okHandler())

	anonymous := httptest.NewRequest(http.MethodGet, "/api/translator/console-logs", nil)
	rec := httptest.NewRecorder()
	gate.ServeHTTP(rec, anonymous)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous console status = %d", rec.Code)
	}

	keyReq := httptest.NewRequest(http.MethodGet, "/api/translator/console-logs", nil)
	keyReq.Header.Set("Authorization", "Bearer valid-token")
	rec = httptest.NewRecorder()
	gate.ServeHTTP(rec, keyReq)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("client API key console status = %d", rec.Code)
	}

	token, err := auth.Sign(auth.Secret(), time.Now())
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	cookieReq := httptest.NewRequest(http.MethodGet, "/api/translator/console-logs", nil)
	cookieReq.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	rec = httptest.NewRecorder()
	gate.ServeHTTP(rec, cookieReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard session console status = %d", rec.Code)
	}
}

func TestRequireDashboardAuth_ProtectsAntigravityExchange(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	gate := RequireDashboardAuth(repo)(okHandler())
	req := httptest.NewRequest(http.MethodPost, "/api/oauth/antigravity/exchange", nil)
	rec := httptest.NewRecorder()
	gate.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, expected 401", rec.Code)
	}
}

// The OAuth proxy start/stop routes are GETs with side effects: they bind or
// release a loopback listener and register the caller's state and verifier. A
// top-level cross-site GET carries the SameSite=Lax session cookie, so the
// method-gated Origin check does not cover them; they need the check too.
func TestRequireDashboardAuthChecksOriginOnOAuthProxyControlGETs(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	gate := RequireDashboardAuth(repo)(okHandler())
	token, err := auth.Sign(auth.Secret(), time.Now())
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	serve := func(path string, headers map[string]string) int {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec.Code
	}

	paths := []string{
		"/api/oauth/openference/start-proxy",
		"/api/oauth/openference/stop-proxy",
		"/api/oauth/codex/start-proxy",
		"/api/oauth/codex/stop-proxy",
		"/api/oauth/devin-desktop/start-proxy",
		"/api/oauth/devin-desktop/stop-proxy",
	}
	for _, path := range paths {
		if code := serve(path, map[string]string{"Origin": "https://evil.example"}); code != http.StatusForbidden {
			t.Errorf("cross-site GET %s = %d, want 403", path, code)
		}
		if code := serve(path, map[string]string{"Origin": "http://example.com"}); code != http.StatusOK {
			t.Errorf("same-origin GET %s = %d, want 200", path, code)
		}
	}
	// A read-only proxy GET is not a side effect and stays reachable.
	if code := serve("/api/oauth/codex/poll-status", map[string]string{"Origin": "https://evil.example"}); code != http.StatusOK {
		t.Errorf("cross-site GET poll-status = %d, want 200", code)
	}
}

// RequireAdminAuth fronts shutdown, self-update, auto-update and the health
// reset, all state-changing. A cross-site request must not carry the victim's
// authority into them, so the same Origin/Sec-Fetch-Site check the dashboard
// gate applies has to run here too, before any credential is honoured.
func TestRequireAdminAuthRejectsCrossSiteMutation(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")

	gate := RequireAdminAuth()(okHandler())
	serve := func(method, path, origin string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set(auth.CLITokenHeader, auth.CLIToken())
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := serve(http.MethodPost, "/api/version/shutdown", "https://evil.example"); code != http.StatusForbidden {
		t.Errorf("cross-site POST shutdown = %d, want 403", code)
	}
	// Same-origin (Origin host equals the request Host) still passes.
	if code := serve(http.MethodPost, "/api/version/shutdown", "http://example.com"); code != http.StatusOK {
		t.Errorf("same-origin POST shutdown = %d, want 200", code)
	}
	// No Origin at all is the CLI/curl shape and stays allowed.
	if code := serve(http.MethodPost, "/api/version/shutdown", ""); code != http.StatusOK {
		t.Errorf("CLI POST shutdown = %d, want 200", code)
	}
	// A cross-site GET is not a state change and is not checked.
	if code := serve(http.MethodGet, "/api/update/debug", "https://evil.example"); code != http.StatusOK {
		t.Errorf("cross-site GET = %d, want 200", code)
	}
}

func TestRequireAdminAuth(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())

	gate := RequireAdminAuth()(okHandler())
	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec
	}

	// Unauthenticated → 401
	if rec := serve(httptest.NewRequest(http.MethodPost, "/api/version/shutdown", nil)); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for unauthenticated shutdown, got %d", rec.Code)
	}

	// API key → 401 (API keys cannot perform admin shutdown/update)
	apiKeyReq := httptest.NewRequest(http.MethodPost, "/api/version/shutdown", nil)
	apiKeyReq.Header.Set("Authorization", "Bearer any-key")
	if rec := serve(apiKeyReq); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for API key shutdown, got %d", rec.Code)
	}

	// Valid CLI token → 200 OK
	cliReq := httptest.NewRequest(http.MethodPost, "/api/version/shutdown", nil)
	cliReq.Header.Set(auth.CLITokenHeader, auth.CLIToken())
	if rec := serve(cliReq); rec.Code != http.StatusOK {
		t.Errorf("expected 200 for CLI token shutdown, got %d", rec.Code)
	}

	// Valid signed session cookie → 200 OK
	token, err := auth.Sign(auth.Secret(), time.Now())
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	cookieReq := httptest.NewRequest(http.MethodPost, "/api/version/shutdown", nil)
	cookieReq.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	if rec := serve(cookieReq); rec.Code != http.StatusOK {
		t.Errorf("expected 200 for session cookie shutdown, got %d", rec.Code)
	}
}

// The dashboard password header is a step-up credential the middleware cannot
// verify: checking it needs the stored bcrypt hash, which lives in a repo the
// gate does not hold. Only the backup download re-verifies the value itself, so
// only that path may treat the header's presence as anything at all.
//
// When the gate honoured the header on every always-protected path, any caller
// who could set one arbitrary header reached shutdown, self-update, health reset
// and the OAuth auto-imports, because none of those handlers check a credential
// of their own. These cases pin the header to the one path that can honour it.
func TestPasswordHeaderIsHonouredOnlyWhereTheHandlerVerifiesIt(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	adminGate := RequireAdminAuth()(okHandler())
	dashGate := RequireDashboardAuth(repo)(okHandler())

	serve := func(gate http.Handler, path string) int {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set(DashboardPasswordHeader, "not-the-password")
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec.Code
	}

	paths := []struct {
		path    string
		admin   bool
		dash    bool
		handler string
	}{
		{path: "/api/version/shutdown", admin: true, dash: true, handler: "HandleShutdown"},
		{path: "/api/version/update", admin: true, dash: true, handler: "HandleTriggerUpdate"},
		{path: "/admin/health/reset", admin: true, dash: true, handler: "inline health reset"},
		{path: "/api/shutdown", dash: true, handler: "unregistered but still gated"},
		{path: "/api/oauth/cursor/auto-import", dash: true, handler: "HandleCursorAutoImport"},
		{path: "/api/oauth/kiro/auto-import", dash: true, handler: "HandleKiroAutoImport"},
	}

	for _, tt := range paths {
		t.Run(tt.path, func(t *testing.T) {
			if tt.admin {
				if code := serve(adminGate, tt.path); code != http.StatusUnauthorized {
					t.Errorf("RequireAdminAuth: password header reached %s (status %d), want 401",
						tt.handler, code)
				}
			}
			if code := serve(dashGate, tt.path); code != http.StatusUnauthorized {
				t.Errorf("RequireDashboardAuth: password header reached %s (status %d), want 401",
					tt.handler, code)
			}
		})
	}

	// The backup download is the exception, and it is the reason the header is
	// admitted at all: its handler re-checks the value, so a wrong one still
	// fails there. Reaching the handler is the whole point — the 401 must come
	// from the credential check, not from the gate.
	t.Run("backup download still reaches its handler", func(t *testing.T) {
		if !IsAlwaysProtectedPath(PasswordHeaderCarriesOwnAuth) {
			t.Fatalf("%s is not always-protected; the gate would never consult the header",
				PasswordHeaderCarriesOwnAuth)
		}
		req := httptest.NewRequest(http.MethodGet, PasswordHeaderCarriesOwnAuth, nil)
		req.Header.Set(DashboardPasswordHeader, "not-the-password")
		rec := httptest.NewRecorder()
		dashGate.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("password header did not reach the export handler: status %d, want 200 from the ok handler",
				rec.Code)
		}
	})
}

// A session or the CLI token still authorizes every always-protected path; the
// scoping above must not narrow the credentials those paths already accepted.
func TestPasswordHeaderScopeKeepsOtherCredentialsWorking(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	adminGate := RequireAdminAuth()(okHandler())
	dashGate := RequireDashboardAuth(repo)(okHandler())
	token, err := auth.Sign(auth.Secret(), time.Now())
	if err != nil {
		t.Fatalf("sign: %v", err)
	}

	for _, path := range []string{
		"/api/version/shutdown",
		"/api/version/update",
		PasswordHeaderCarriesOwnAuth,
		"/api/settings/database/prune",
		"/api/settings/database/prune-usage",
		"/api/settings/database/vacuum",
	} {
		if !IsAlwaysProtectedPath(path) {
			t.Errorf("%s is not always-protected: a destructive settings route would answer an unauthenticated local caller when requireLogin is off", path)
		}
		cliReq := httptest.NewRequest(http.MethodPost, path, nil)
		cliReq.Header.Set(auth.CLITokenHeader, auth.CLIToken())
		if rec := httptest.NewRecorder(); func() int {
			adminGate.ServeHTTP(rec, cliReq)
			return rec.Code
		}() != http.StatusOK {
			t.Errorf("RequireAdminAuth: CLI token refused on %s (status %d), want 200", path, rec.Code)
		}

		cookieReq := httptest.NewRequest(http.MethodPost, path, nil)
		cookieReq.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		if rec := httptest.NewRecorder(); func() int {
			dashGate.ServeHTTP(rec, cookieReq)
			return rec.Code
		}() != http.StatusOK {
			t.Errorf("RequireDashboardAuth: session cookie refused on %s (status %d), want 200", path, rec.Code)
		}
	}
}

// The dashboard's API-key fallback is the same credential the engine path
// authenticates, so it must enforce the same F-14 contract: active AND not
// expired. Expiry is a revenue control — a key sold with a contract end date
// that could still list keys, read usage and rotate credentials through the
// dashboard would make the engine path's 401 a control that stopped nothing
// but the chat lane.
func TestDashboardApiKeyFallbackEnforcesExpiry(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	yesterday := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	tomorrow := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	_, err := database.Exec(`INSERT INTO apiKeys (id, key, name, machineId, isActive, createdAt, expiresAt) VALUES
		('exp-past', 'expired-token', 'Expired Key', 'mac-e', 1, '2026-07-18T00:00:00Z', ?),
		('exp-future', 'live-token', 'Live Key', 'mac-l', 1, '2026-07-18T00:00:00Z', ?),
		('exp-blank', 'blank-expiry-token', 'No Expiry Key', 'mac-b', 1, '2026-07-18T00:00:00Z', ''),
		('exp-junk', 'junk-expiry-token', 'Junk Expiry Key', 'mac-j', 1, '2026-07-18T00:00:00Z', 'not-a-timestamp');`,
		yesterday, tomorrow)
	if err != nil {
		t.Fatalf("seed expiry keys: %v", err)
	}

	gate := RequireDashboardAuth(repo)(okHandler())
	serve := func(bearer string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/providers/catalog", nil)
		req.Header.Set("Authorization", "Bearer "+bearer)
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := serve("expired-token"); code != http.StatusUnauthorized {
		t.Errorf("expired key on dashboard API = %d, want 401", code)
	}
	if code := serve("live-token"); code != http.StatusOK {
		t.Errorf("unexpired key on dashboard API = %d, want 200", code)
	}
	if code := serve("blank-expiry-token"); code != http.StatusOK {
		t.Errorf("key with no expiry stamp = %d, want 200", code)
	}
	// An unparseable stamp never expires — the same fail-open contract the
	// engine path keeps (auth.go apiKeyExpired): the dashboard refuses
	// malformed values at write time, so one that got here must not brick the
	// key outright.
	if code := serve("junk-expiry-token"); code != http.StatusOK {
		t.Errorf("key with unparseable expiry stamp = %d, want 200", code)
	}
}

func TestRequireDashboardPage_Redirects(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	page := RequireDashboardPage(repo)(okHandler())

	rec := httptest.NewRecorder()
	page.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 to /login, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("expected Location /login, got %q", loc)
	}

	// With requireLogin off the page is served directly.
	if err := repo.UpdateSettingsRaw(map[string]any{"requireLogin": false}); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	rec = httptest.NewRecorder()
	page.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("expected 200 when requireLogin=false, got %d", rec.Code)
	}
}

// TestRequireDashboardSessionAuth pins the caller policy the install-intelligence
// endpoints (security log, notifications, teams) sit behind: a dashboard session
// or the local CLI token passes, an engine client API key does not, and an
// install with login disabled stays open because it has no session to present.
// RequireDashboardSessionAuth mounts the console-log DELETE and level PUT. The
// session cookie is SameSite=Lax, so a same-site origin still carries it; the
// mutation must therefore pass the same Origin check RequireDashboardAuth
// applies, or a sibling subdomain can clear the operator's log buffer.
func TestRequireDashboardSessionAuthRejectsCrossSiteMutation(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	gate := RequireDashboardSessionAuth(repo)(okHandler())
	token, err := auth.Sign(auth.Secret(), time.Now())
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	serve := func(method, path, origin string) int {
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec.Code
	}

	for _, tc := range []struct{ method, path string }{
		{http.MethodDelete, "/api/translator/console-logs"},
		{http.MethodPut, "/api/translator/console-logs/level"},
	} {
		if code := serve(tc.method, tc.path, "https://evil.example"); code != http.StatusForbidden {
			t.Errorf("cross-site %s %s = %d, want 403", tc.method, tc.path, code)
		}
		if code := serve(tc.method, tc.path, "http://example.com"); code != http.StatusOK {
			t.Errorf("same-origin %s %s = %d, want 200", tc.method, tc.path, code)
		}
	}
}

func TestRequireDashboardSessionAuth(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)

	gate := RequireDashboardSessionAuth(repo)(okHandler())

	serve := func(req *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec
	}

	// No credentials, requireLogin on → rejected.
	if rec := serve(httptest.NewRequest(http.MethodGet, "/api/security-log", nil)); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 without credentials, got %d", rec.Code)
	}

	// A valid engine client API key is refused: it is the credential handed to
	// a client app, and the security log names the install's failed attempts.
	keyedReq := httptest.NewRequest(http.MethodGet, "/api/security-log", nil)
	keyedReq.Header.Set("Authorization", "Bearer valid-token")
	if rec := serve(keyedReq); rec.Code != http.StatusForbidden {
		t.Errorf("expected 403 for a client api key, got %d", rec.Code)
	}

	// The derived CLI token passes; an arbitrary header value does not.
	cliReq := httptest.NewRequest(http.MethodGet, "/api/security-log", nil)
	cliReq.Header.Set(auth.CLITokenHeader, auth.CLIToken())
	if rec := serve(cliReq); rec.Code != http.StatusOK {
		t.Errorf("expected CLI token to pass, got %d", rec.Code)
	}
	bogusReq := httptest.NewRequest(http.MethodGet, "/api/security-log", nil)
	bogusReq.Header.Set(auth.CLITokenHeader, "any-local-cli-token")
	if rec := serve(bogusReq); rec.Code != http.StatusUnauthorized {
		t.Errorf("expected bogus CLI token to be rejected, got %d", rec.Code)
	}

	// A real signed session cookie passes.
	token, err := auth.Sign(auth.Secret(), time.Now())
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	cookieReq := httptest.NewRequest(http.MethodGet, "/api/notifications", nil)
	cookieReq.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	if rec := serve(cookieReq); rec.Code != http.StatusOK {
		t.Errorf("expected signed cookie to pass, got %d", rec.Code)
	}

	// requireLogin disabled → open, the local install has no session to present.
	if err := repo.UpdateSettingsRaw(map[string]any{"requireLogin": false}); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	if rec := serve(httptest.NewRequest(http.MethodGet, "/api/teams", nil)); rec.Code != http.StatusOK {
		t.Errorf("expected open gate when requireLogin=false, got %d", rec.Code)
	}
}
