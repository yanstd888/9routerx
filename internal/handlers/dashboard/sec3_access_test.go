// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

// Regression tests for the section-3 access-control cluster: the dashboard
// login gates, the scoped-token limits, the backup step-ups and the one-time
// backup codes. Each test names the finding it pins.

import (
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"

	"9routerx/proxy/internal/auth"
	"9routerx/proxy/internal/db"
	"9routerx/proxy/internal/keikey"
	"9routerx/proxy/internal/middleware"
)

// mintDashboardAccessToken stores one live access token so the scope helpers
// resolve it the way a minted token would.
func mintDashboardAccessToken(t *testing.T, repo *db.Repo, plaintext, scope string) {
	t.Helper()
	if _, err := repo.RawDB().Exec(`CREATE TABLE IF NOT EXISTS dashboardTokens (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		lookupHash TEXT UNIQUE NOT NULL,
		tokenHash TEXT NOT NULL,
		scope TEXT NOT NULL DEFAULT 'read',
		createdAt TEXT NOT NULL,
		lastUsedAt TEXT DEFAULT '',
		revokedAt TEXT DEFAULT ''
	)`); err != nil {
		t.Fatalf("create dashboardTokens: %v", err)
	}
	hash, err := keikey.Hash(plaintext)
	if err != nil {
		t.Fatalf("hash token: %v", err)
	}
	if err := repo.CreateDashboardToken(context.Background(), "dtok_"+plaintext, "test", hash, keikey.LookupHash(plaintext), scope); err != nil {
		t.Fatalf("create dashboard token: %v", err)
	}
	middleware.InvalidateDashboardTokenCache()
	t.Cleanup(middleware.InvalidateDashboardTokenCache)
}

func clearProxyEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TRUST_PROXY", "false")
	t.Setenv("TRUSTED_PROXIES", "")
	t.Setenv("TRUST_CLOUDFLARE", "false")
	t.Setenv("9ROUTERX_PEER_TOKEN", "")
	t.Setenv("NINEROUTER_PEER_TOKEN", "")
}

// The local operator keeps the rotation path: the guard names only the remote
// caller.
func TestLogin_LocalDefaultPasswordRotationStillWorks(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	body := `{"password":"123456","newPassword":"operator-set"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	h.HandleAuthLogin(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("local default-password rotation = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if !h.verifyDashboardPassword("operator-set") {
		t.Error("the new password must verify")
	}
}

// X-421eecc91e: a loopback reverse proxy or tunnel makes the socket peer
// 127.0.0.1, but the forwarded client is remote, so the default-password guard
// must still fire.
func TestLogin_ProxiedDefaultPasswordMustChange(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	clearProxyEnv(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"123456"}`))
	req.RemoteAddr = "127.0.0.1:5555"
	req.Header.Set("X-Forwarded-For", "203.0.113.10")
	rec := httptest.NewRecorder()
	h.HandleAuthLogin(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("proxied default password = %d %s, want 403", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			t.Error("proxied default-password login must not issue a session cookie")
		}
	}
}

// X-421eecc91e: reaching the dashboard over the configured tunnel host is
// remote even when the tunnel connects from loopback.
func TestLogin_TunnelHostDefaultPasswordMustChange(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)
	if err := repo.UpdateSettingsRaw(map[string]any{
		"tunnelUrl":             "https://tunnel.example.com",
		"tunnelDashboardAccess": true,
	}); err != nil {
		t.Fatalf("seed tunnel: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"123456"}`))
	req.RemoteAddr = "127.0.0.1:5555"
	req.Host = "tunnel.example.com"
	rec := httptest.NewRecorder()
	h.HandleAuthLogin(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("tunnel-host default password = %d %s, want 403", rec.Code, rec.Body.String())
	}
}

// F-8d12ed7d89 / X-6badfb0f0b: a write-scope token must not be able to flip
// requireLogin off or replace the TOTP enrollment; the admin scope still can.
func TestUpdateSettings_AuthCriticalKeysNeedAdminScope(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	const writeToken = "9rdt_write_auth_settings"
	const adminToken = "9rdt_admin_auth_settings"
	mintDashboardAccessToken(t, repo, writeToken, db.DashboardTokenScopeWrite)
	mintDashboardAccessToken(t, repo, adminToken, db.DashboardTokenScopeAdmin)

	for _, body := range []string{
		`{"requireLogin":false}`,
		`{"totp":{"enabled":true,"secret":"ATTACKER"}}`,
		`{"oidcClientSecret":"attacker"}`,
	} {
		req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(body))
		req.Header.Set(middleware.DashboardAccessTokenHeader, writeToken)
		rec := httptest.NewRecorder()
		h.HandleUpdateSettings(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("write token on %s = %d, want 403", body, rec.Code)
		}
	}
	raw, err := repo.GetSettingsRaw()
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	if v, ok := raw["requireLogin"]; ok && v == false {
		t.Error("write token changed requireLogin")
	}
	if _, ok := raw["totp"]; ok {
		t.Error("write token wrote the totp blob")
	}

	// The admin scope is the session's equal and keeps the write.
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"requireLogin":false}`))
	req.Header.Set(middleware.DashboardAccessTokenHeader, adminToken)
	rec := httptest.NewRecorder()
	h.HandleUpdateSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin token on requireLogin = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

// F-fb27d68579: the login limiter is reserved before the password is verified,
// so the bound holds even when every request is still in flight. A brute-force
// burst cannot verify more than five passwords per lockout window.
func TestLoginAttemptLimitReservedAtomically(t *testing.T) {
	auth.ResetLoginLimiter()
	t.Cleanup(auth.ResetLoginLimiter)

	const ip = "203.0.113.55"
	for i := 1; i <= 5; i++ {
		if locked, _ := auth.ReserveLoginAttempt(ip); locked {
			t.Fatalf("attempt %d locked before the five-attempt bound", i)
		}
	}
	if locked, _ := auth.ReserveLoginAttempt(ip); !locked {
		t.Fatal("the sixth attempt must be refused before any password is verified")
	}
}

// X-62349304c2 / X-59636c5098: the backup download's password step-up must not
// accept the well-known default from a remote caller.
func TestExportDatabase_DefaultPasswordRefusedRemotely(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	req := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	req.Header.Set(passwordHeader, defaultInitialPassword)
	rec := httptest.NewRecorder()
	h.HandleExportDatabase(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatalf("remote default password exported the database: %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "providerConnections") {
		t.Error("the refused export must not carry the backup payload")
	}
}

// X-62349304c2: a tunnel whose dashboard access is disabled must refuse the
// password step-up too, exactly like the login route.
func TestExportDatabase_TunnelRefusedEvenWithPassword(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)
	storePassword(t, repo, "correct-horse")
	if err := repo.UpdateSettingsRaw(map[string]any{
		"tunnelUrl":             "https://tunnel.example.com",
		"tunnelDashboardAccess": false,
	}); err != nil {
		t.Fatalf("seed tunnel: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	req.Host = "tunnel.example.com"
	req.Header.Set(passwordHeader, "correct-horse")
	rec := httptest.NewRecorder()
	h.HandleExportDatabase(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatalf("tunnel export with dashboard access disabled = %d, want refusal", rec.Code)
	}
}

// X-ab26c2eaa6: the restore path accepts the same password header and must
// apply the same remote default-password refusal.
func TestImportDatabase_DefaultPasswordRefusedRemotely(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	body := `{"settings":{},"providerConnections":[]}`
	req := httptest.NewRequest(http.MethodPost, "/api/settings/database", strings.NewReader(body))
	req.Header.Set(passwordHeader, defaultInitialPassword)
	rec := httptest.NewRecorder()
	h.HandleImportDatabase(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("remote default-password restore = %d %s, want 401", rec.Code, rec.Body.String())
	}
}

// X-0329cb6989: the auto-backup restore/delete actions need the same password
// step-up the import route performs.
func TestAutoBackupRestoreRequiresPasswordStepUp(t *testing.T) {
	authTestEnv(t)
	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)
	storePassword(t, repo, "step-up-pass")
	if err := repo.SetAutoBackupConfig(context.Background(), db.AutoBackupConfig{Destination: t.TempDir()}); err != nil {
		t.Fatalf("seed config: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/settings/auto-backup", strings.NewReader(`{"action":"restore","file":"missing.sqlite"}`))
	rec := httptest.NewRecorder()
	h.HandlePostAutoBackup(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("restore without a password = %d %s, want 401", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/settings/auto-backup", strings.NewReader(`{"action":"restore","file":"missing.sqlite"}`))
	req.Header.Set(passwordHeader, "step-up-pass")
	rec = httptest.NewRecorder()
	h.HandlePostAutoBackup(rec, req)
	if rec.Code == http.StatusUnauthorized {
		t.Fatalf("the password must authorize the restore, got %d", rec.Code)
	}
}

// X-1880de077f: rotating the dashboard password must invalidate the sessions
// issued before it, and hand the caller a fresh one.
func TestPasswordRotationRevokesSessions(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	storePassword(t, repo, "old-pass")
	h := NewDashboardHandler(repo)

	oldFloor := auth.RevokedBefore()
	t.Cleanup(func() { auth.SeedRevokedBefore(oldFloor) })
	// A floor left in the future by another test would push this login's iat
	// above the floor that the rotation then stamps, and the stolen cookie
	// would survive - the test would fail for the wrong reason.
	auth.SeedRevokedBefore(0)

	login := postLogin(t, h, "old-pass")
	if login.Code != http.StatusOK {
		t.Fatalf("login = %d", login.Code)
	}
	var stolen *http.Cookie
	for _, c := range login.Result().Cookies() {
		if c.Name == auth.CookieName {
			stolen = c
		}
	}
	if stolen == nil || stolen.Value == "" {
		t.Fatal("login issued no session cookie")
	}

	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"currentPassword":"old-pass","newPassword":"new-pass"}`))
	req.AddCookie(stolen)
	rec := httptest.NewRecorder()
	h.HandleUpdateSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotation = %d %s", rec.Code, rec.Body.String())
	}

	if auth.Verify(stolen.Value, auth.Secret()) {
		t.Error("the pre-rotation session must stop verifying")
	}
	fresh := ""
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName {
			fresh = c.Value
		}
	}
	if fresh == "" {
		t.Fatal("rotation must issue a fresh session cookie to the caller")
	}
	if !auth.Verify(fresh, auth.Secret()) {
		t.Error("the fresh cookie must verify")
	}
}

// X-64c0caad3e: a cross-site POST to logout must not clear the cookie or
// revoke every session.
func TestLogoutRejectsCrossSiteOrigin(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	storePassword(t, repo, "s3cret-pass")
	h := NewDashboardHandler(repo)

	oldFloor := auth.RevokedBefore()
	t.Cleanup(func() { auth.SeedRevokedBefore(oldFloor) })
	auth.SeedRevokedBefore(0)

	login := postLogin(t, h, "s3cret-pass")
	if login.Code != http.StatusOK {
		t.Fatalf("login = %d", login.Code)
	}
	cookie := login.Result().Cookies()[0]

	req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cookie.Value})
	rec := httptest.NewRecorder()
	h.HandleAuthLogout(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site logout = %d, want 403", rec.Code)
	}
	if !auth.Verify(cookie.Value, auth.Secret()) {
		t.Error("a cross-site logout must not revoke the victim's session")
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName && c.MaxAge < 0 {
			t.Error("a cross-site logout must not clear the cookie")
		}
	}
}

// X-1e5f7c6c01 / X-69c2a072dd: two concurrent logins with the same one-time
// backup code must mint exactly one session.
func TestBackupCodeSingleUseUnderConcurrency(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	storePassword(t, repo, "s3cret-pass")
	hash, err := bcrypt.GenerateFromPassword([]byte("backup-code-1"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	h := NewDashboardHandler(repo)
	if err := h.writeTOTPConfig(auth.TOTPConfig{
		Enabled:     true,
		Secret:      "JBSWY3DPEHPK3PXP",
		BackupCodes: []string{string(hash)},
	}); err != nil {
		t.Fatalf("seed totp: %v", err)
	}
	t.Cleanup(func() { auth.SetTOTPConfig(auth.TOTPConfig{}) })

	const racers = 2
	start := make(chan struct{})
	codes := make([]int, racers)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
				strings.NewReader(`{"password":"s3cret-pass","code":"backup-code-1"}`))
			rec := httptest.NewRecorder()
			h.HandleAuthLogin(rec, req)
			codes[i] = rec.Code
		}(i)
	}
	close(start)
	wg.Wait()

	successes := 0
	for _, code := range codes {
		if code == http.StatusOK {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("%d sessions minted from one backup code, want exactly 1 (codes %v)", successes, codes)
	}
}

// X-1880de077f: enabling the second factor must invalidate sessions minted
// before it existed, and refresh the caller's own.
func TestTOTPEnrollmentRevokesSessions(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	storePassword(t, repo, "s3cret-pass")
	h := NewDashboardHandler(repo)

	oldFloor := auth.RevokedBefore()
	t.Cleanup(func() {
		auth.SeedRevokedBefore(oldFloor)
		auth.SetTOTPConfig(auth.TOTPConfig{})
	})

	login := postLogin(t, h, "s3cret-pass")
	if login.Code != http.StatusOK {
		t.Fatalf("login = %d", login.Code)
	}
	cookie := login.Result().Cookies()[0]

	startRec := httptest.NewRecorder()
	h.HandleTOTPEnrollStart(startRec, httptest.NewRequest(http.MethodPost, "/api/auth/totp/enroll-start", nil))
	if startRec.Code != http.StatusOK {
		t.Fatalf("enroll-start = %d %s", startRec.Code, startRec.Body.String())
	}
	var staged struct {
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(startRec.Body.Bytes(), &staged); err != nil {
		t.Fatalf("decode staged secret: %v", err)
	}
	code, err := totp.GenerateCode(staged.Secret, time.Now())
	if err != nil {
		t.Fatalf("generate code: %v", err)
	}

	verifyReq := httptest.NewRequest(http.MethodPost, "/api/auth/totp/enroll-verify", strings.NewReader(`{"code":"`+code+`"}`))
	verifyReq.AddCookie(cookie)
	verifyRec := httptest.NewRecorder()
	h.HandleTOTPEnrollVerify(verifyRec, verifyReq)
	if verifyRec.Code != http.StatusOK {
		t.Fatalf("enroll-verify = %d %s", verifyRec.Code, verifyRec.Body.String())
	}

	if auth.Verify(cookie.Value, auth.Secret()) {
		t.Error("the pre-enrollment session must stop verifying")
	}
	fresh := ""
	for _, c := range verifyRec.Result().Cookies() {
		if c.Name == auth.CookieName {
			fresh = c.Value
		}
	}
	if fresh == "" {
		t.Fatal("enrollment must refresh the caller's cookie")
	}
	if !auth.Verify(fresh, auth.Secret()) {
		t.Error("the fresh cookie must verify")
	}
}
