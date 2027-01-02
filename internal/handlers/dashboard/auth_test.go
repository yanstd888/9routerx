// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	json "encoding/json/v2"

	"golang.org/x/crypto/bcrypt"

	"github.com/yanstd888/9routerx/internal/auth"
	"github.com/yanstd888/9routerx/internal/db"
)

// authTestEnv pins the JWT secret and data dir so session cookies are
// deterministic and tests never touch the real ~/.9router.
func authTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("JWT_SECRET", "dashboard-auth-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
}

func storePassword(t *testing.T, repo *db.Repo, password string) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	if err := repo.UpdateSettingsRaw(map[string]any{"password": string(hash)}); err != nil {
		t.Fatalf("store password: %v", err)
	}
}

func postLogin(t *testing.T, h *DashboardHandler, password string) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"password":` + mustJSON(t, password) + `}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
	req.Host = "127.0.0.1:20128"
	rec := httptest.NewRecorder()
	h.HandleAuthLogin(rec, req)
	return rec
}

func mustJSON(t *testing.T, v string) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func TestHandleAuthLogin_InvalidPassword(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupTestDB(t)
	defer cleanup()

	rec := postLogin(t, NewDashboardHandler(repo), "wrong")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Invalid password") {
		t.Errorf("expected Invalid password message, got %s", rec.Body.String())
	}
}
func TestHandleAuthLogin_SetsSessionCookie(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	storePassword(t, repo, "s3cret-pass")
	rec := postLogin(t, NewDashboardHandler(repo), "s3cret-pass")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	var session *http.Cookie
	for _, c := range cookies {
		if c.Name == auth.CookieName {
			session = c
		}
	}
	if session == nil {
		t.Fatalf("expected an %s cookie, got %v", auth.CookieName, cookies)
	}
	if !session.HttpOnly {
		t.Error("session cookie must be httpOnly")
	}
	if !auth.Verify(session.Value, auth.Secret()) {
		t.Error("session cookie must carry a verifiable token")
	}
}

func TestHandleAuthStatus_SessionRoundTrip(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	storePassword(t, repo, "s3cret-pass")
	h := NewDashboardHandler(repo)

	// Anonymous: requireLogin defaults on, and no session.
	rec := httptest.NewRecorder()
	h.HandleAuthStatus(rec, httptest.NewRequest(http.MethodGet, "/api/auth/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var status map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if status["requireLogin"] != true {
		t.Errorf("expected requireLogin true when unset, got %v", status["requireLogin"])
	}
	if status["authenticated"] != false {
		t.Errorf("expected authenticated false, got %v", status["authenticated"])
	}
	if status["hasPassword"] != true {
		t.Errorf("expected hasPassword true, got %v", status["hasPassword"])
	}

	// With the login cookie, the same endpoint reports authenticated.
	login := postLogin(t, h, "s3cret-pass")
	req := httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	for _, c := range login.Result().Cookies() {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	h.HandleAuthStatus(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &status)
	if status["authenticated"] != true {
		t.Errorf("expected authenticated true with cookie, got %v", status["authenticated"])
	}
}

func TestHandleRequireLogin_ReflectsSetting(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	read := func() map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		h.HandleRequireLogin(rec, httptest.NewRequest(http.MethodGet, "/api/settings/require-login", nil))
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return out
	}

	if got := read()["requireLogin"]; got != true {
		t.Errorf("unset requireLogin should be true, got %v", got)
	}
	if err := repo.UpdateSettingsRaw(map[string]any{"requireLogin": false}); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	if got := read()["requireLogin"]; got != false {
		t.Errorf("requireLogin false should be honored, got %v", got)
	}
}

func TestHandleAuthLogout_ClearsCookie(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()

	rec := httptest.NewRecorder()
	NewDashboardHandler(repo).HandleAuthLogout(rec, httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	found := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName {
			found = true
			if c.Value != "" {
				t.Errorf("logout cookie should be empty, got %q", c.Value)
			}
			if c.MaxAge >= 0 {
				t.Errorf("logout cookie should expire immediately, got MaxAge %d", c.MaxAge)
			}
		}
	}
	if !found {
		t.Fatal("logout must clear the session cookie")
	}
}

func TestHandleAuthLogin_LocksOutAfterFiveFails(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	var last *httptest.ResponseRecorder
	for range 5 {
		last = postLogin(t, h, "wrong")
	}
	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on the 5th failure, got %d: %s", last.Code, last.Body.String())
	}
	if last.Header().Get("Retry-After") == "" {
		t.Error("lockout response must carry a Retry-After header")
	}
	var out map[string]any
	if err := json.Unmarshal(last.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode lockout: %v", err)
	}
	if _, ok := out["retryAfter"]; !ok {
		t.Error("lockout body must include retryAfter")
	}
	if _, ok := out["resetHint"]; !ok {
		t.Error("lockout body must include resetHint")
	}
	if rec := postLogin(t, h, "wrong"); rec.Code != http.StatusTooManyRequests {
		t.Errorf("locked bucket must stay 429, got %d", rec.Code)
	}
}

func TestHandleAuthLogin_RemoteDefaultPasswordMustChange(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	body := `{"password":"123456"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
	req.RemoteAddr = "203.0.113.10:1234"
	req.Host = "203.0.113.10:20130"
	rec := httptest.NewRecorder()
	h.HandleAuthLogin(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for remote default password, got %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out["mustChangePassword"] != true {
		t.Errorf("expected mustChangePassword=true, got %v", out["mustChangePassword"])
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			t.Error("remote default login must not issue a session cookie")
		}
	}
}

// A remote caller on the well-known default password must not rotate it and
// walk away with a session (F-8db4d4d2cc): the remote fresh-install guard
// gates the newPassword path too. The local operator keeps the rotation path
// in TestLogin_LocalDefaultPasswordRotationStillWorks.
func TestHandleAuthLogin_RemoteDefaultPasswordRotationRefused(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	body := `{"password":"123456","newPassword":"custom-new-password"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
	req.RemoteAddr = "203.0.113.10:1234"
	req.Host = "203.0.113.10:20130"
	rec := httptest.NewRecorder()
	h.HandleAuthLogin(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for remote default-password rotation, got %d: %s", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			t.Error("remote default-password rotation must not issue a session cookie")
		}
	}
	if h.verifyDashboardPassword("custom-new-password") {
		t.Error("the password must not have been rotated")
	}
	if !h.verifyDashboardPassword("123456") {
		t.Error("the default password must still be the stored credential")
	}
}

func TestHandleAuthLogin_TunnelAndSSOGates(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	storePassword(t, repo, "s3cret-pass")
	h := NewDashboardHandler(repo)

	if err := repo.UpdateSettingsRaw(map[string]any{
		"tunnelUrl": "https://tunnel.example.com",
	}); err != nil {
		t.Fatalf("seed tunnel: %v", err)
	}
	tunnelReq := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"s3cret-pass"}`))
	tunnelReq.Host = "tunnel.example.com"
	tunnelRec := httptest.NewRecorder()
	auth.ResetLoginLimiter()
	h.HandleAuthLogin(tunnelRec, tunnelReq)
	if tunnelRec.Code != http.StatusForbidden {
		t.Errorf("expected 403 for tunnel login, got %d: %s", tunnelRec.Code, tunnelRec.Body.String())
	}

	if err := repo.UpdateSettingsRaw(map[string]any{
		"tunnelDashboardAccess": true,
		"authMode":              "sso",
		"ssoType":               "oidc",
		"oidcIssuerUrl":         "https://idp.example.com",
		"oidcClientId":          "client-id",
		"oidcClientSecret":      "client-secret",
	}); err != nil {
		t.Fatalf("seed sso: %v", err)
	}
	// Fork fail-safe: no OIDC/SAML login flow exists in this build, so a
	// stored authMode=sso must not lock password login out.
	auth.ResetLoginLimiter()
	if rec := postLogin(t, h, "s3cret-pass"); rec.Code != http.StatusOK {
		t.Errorf("expected 200 for password login despite stored authMode=sso, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestHandleUpdateSettings_RejectsSSOAuthMode pins the save-time half: SSO
// modes are refused with a clear error instead of being stored and locking
// the operator out; password mode stays valid.
func TestHandleUpdateSettings_RejectsSSOAuthMode(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.HandleUpdateSettings(rec, req)
		return rec
	}
	for _, mode := range []string{"sso", "oidc", "saml", "SSO"} {
		rec := put(`{"authMode":"` + mode + `"}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("authMode=%s: got %d, want 400: %s", mode, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "not supported") {
			t.Errorf("authMode=%s: error should explain SSO is unsupported, got %s", mode, rec.Body.String())
		}
	}
	if rec := put(`{"authMode":"password"}`); rec.Code != http.StatusOK {
		t.Errorf("authMode=password: got %d, want 200: %s", rec.Code, rec.Body.String())
	}
	raw, err := repo.GetSettingsRaw()
	if err != nil {
		t.Fatalf("GetSettingsRaw: %v", err)
	}
	if raw["authMode"] != "password" {
		t.Errorf("stored authMode = %v, want password (rejected saves must not persist)", raw["authMode"])
	}
}

// TestLegacySSOStoredMode_LoginPageAndSaves pins the recovery path for a
// stored legacy SSO mode: auth status reports the effective password mode
// (so the login page shows the password form), and a profile save that
// round-trips the stored value unchanged is not rejected wholesale.
func TestLegacySSOStoredMode_LoginPageAndSaves(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)
	if err := repo.UpdateSettingsRaw(map[string]any{
		"authMode":         "oidc",
		"oidcIssuerUrl":    "https://idp.example.com",
		"oidcClientId":     "client-id",
		"oidcClientSecret": "client-secret",
	}); err != nil {
		t.Fatalf("seed legacy sso: %v", err)
	}

	rec := httptest.NewRecorder()
	h.HandleAuthStatus(rec, httptest.NewRequest(http.MethodGet, "/api/auth/status", nil))
	var status map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if status["authMode"] != "password" {
		t.Errorf("authMode = %v, want effective password for stored legacy oidc", status["authMode"])
	}
	if status["oidcConfigured"] != true {
		t.Errorf("oidcConfigured = %v, want true (stored config still reported)", status["oidcConfigured"])
	}

	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r := httptest.NewRecorder()
		h.HandleUpdateSettings(r, req)
		return r
	}
	if r := put(`{"authMode":"oidc","theme":"dark"}`); r.Code != http.StatusOK {
		t.Errorf("unchanged legacy authMode save: got %d, want 200: %s", r.Code, r.Body.String())
	}
	if r := put(`{"authMode":"saml"}`); r.Code != http.StatusBadRequest {
		t.Errorf("switching legacy oidc to saml: got %d, want 400: %s", r.Code, r.Body.String())
	}
}

func TestHandleAuthStatus_SSOFlagsAndIdentity(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	anon := httptest.NewRecorder()
	h.HandleAuthStatus(anon, httptest.NewRequest(http.MethodGet, "/api/auth/status", nil))
	var status map[string]any
	if err := json.Unmarshal(anon.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if status["oidcConfigured"] != false || status["samlConfigured"] != false {
		t.Errorf("expected both SSO flags false, got %v", status)
	}
	if status["oidcName"] != nil || status["samlName"] != nil {
		t.Errorf("anonymous status must null the SSO identity, got %v", status)
	}

	if err := repo.UpdateSettingsRaw(map[string]any{
		"oidcIssuerUrl":    "https://idp.example.com/",
		"oidcClientId":     "client-id",
		"oidcClientSecret": "client-secret",
		"samlEntryPoint":   "https://idp.example.com/sso",
		"samlCert":         "cert-body",
	}); err != nil {
		t.Fatalf("seed sso settings: %v", err)
	}
	flagged := httptest.NewRecorder()
	h.HandleAuthStatus(flagged, httptest.NewRequest(http.MethodGet, "/api/auth/status", nil))
	status = map[string]any{}
	if err := json.Unmarshal(flagged.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if status["oidcConfigured"] != true || status["samlConfigured"] != true {
		t.Errorf("expected both SSO flags true, got %v", status)
	}
}

// TestHandleAuthLogout_RevokesSessions proves the server-side half of logout
// (audit B-06): a caller holding a valid session revokes every earlier token
// and persists the floor, a caller with no session changes nothing, and the
// re-login that follows the logout still works.
func TestHandleAuthLogout_RevokesSessions(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	storePassword(t, repo, "hunter2")
	h := NewDashboardHandler(repo)

	oldFloor := auth.RevokedBefore()
	t.Cleanup(func() { auth.SeedRevokedBefore(oldFloor) })

	loginRec := postLogin(t, h, "hunter2")
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login = %d", loginRec.Code)
	}
	cookie := loginRec.Result().Cookies()[0]
	if cookie.Value == "" {
		t.Fatal("login issued no session cookie")
	}

	// The logout with the session present revokes.
	logoutReq := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logoutReq.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cookie.Value})
	logoutRec := httptest.NewRecorder()
	h.HandleAuthLogout(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout = %d", logoutRec.Code)
	}
	if auth.Verify(cookie.Value, "dashboard-auth-test-secret") {
		t.Error("session token must stop verifying after its holder logs out")
	}
	raw, err := repo.GetSettingsRaw()
	if err != nil {
		t.Fatalf("settings read: %v", err)
	}
	if floor, ok := raw["sessionRevokedBefore"].(float64); !ok || floor <= 0 {
		t.Errorf("settings sessionRevokedBefore = %v, want the persisted floor", raw["sessionRevokedBefore"])
	}

	// The re-login that follows still succeeds (fresh token clamped above the
	// floor) and verifies.
	relogin := postLogin(t, h, "hunter2")
	if relogin.Code != http.StatusOK {
		t.Fatalf("re-login after logout = %d", relogin.Code)
	}
	reCookie := relogin.Result().Cookies()[0]
	if !auth.Verify(reCookie.Value, "dashboard-auth-test-secret") {
		t.Error("re-login after a logout must issue a verifiable session")
	}
}

// TestHandleAuthLogout_NoSessionIsNoRevocation keeps the anonymous logout a
// no-op: a cross-site form POST carrying no cookie must not kick every
// logged-in browser by stamping a new revocation floor.
func TestHandleAuthLogout_NoSessionIsNoRevocation(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	auth.SeedRevokedBefore(0)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	rec := httptest.NewRecorder()
	h.HandleAuthLogout(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout = %d", rec.Code)
	}
	if auth.RevokedBefore() != 0 {
		t.Errorf("anonymous logout moved the revocation floor to %d, want it untouched", auth.RevokedBefore())
	}
	raw, err := repo.GetSettingsRaw()
	if err != nil {
		t.Fatalf("settings read: %v", err)
	}
	if _, ok := raw["sessionRevokedBefore"]; ok {
		t.Error("anonymous logout must not persist a revocation floor")
	}
}

// The INITIAL_PASSWORD shipped in .env.example must not authenticate as an
// admin password (F-e48df6ae07).
func TestVerifyDashboardPasswordRejectsSamplePlaceholder(t *testing.T) {
	authTestEnv(t)
	t.Setenv("INITIAL_PASSWORD", "change-me")
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)
	if h.verifyDashboardPassword("change-me") {
		t.Error("sample .env.example INITIAL_PASSWORD must not authenticate")
	}
}
