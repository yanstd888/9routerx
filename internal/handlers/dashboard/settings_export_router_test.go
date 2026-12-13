// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9routerx/proxy/internal/auth"
)

// The password header is the credential an operator scripting a backup has, and
// the handlers re-verify it themselves with verifyDashboardPassword. That check
// was unreachable over HTTP: /api/settings/database is an always-protected path,
// so RequireAdminAuth refused the request before the handler ever ran — the step-up
// path existed only in tests that mount the handler directly (issue #47).
func TestHandleExportDatabase_PasswordHeaderReachesTheRealRoute(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()

	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)
	storePassword(t, repo, "correct-horse")

	t.Run("correct password header is accepted", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
		req.Header.Set(passwordHeader, "correct-horse")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 with the password header, got %d: %s", rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("expected the JSON backup, got Content-Type %q", ct)
		}
		if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, ".json") {
			t.Errorf("expected a .json download filename, got Content-Disposition %q", cd)
		}
	})

	t.Run("a wrong password header is refused by the handler", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
		req.Header.Set(passwordHeader, "not-the-password")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		// The middleware only lets the request through; the handler is what
		// actually checks the value, so a wrong one must still fail here.
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for a wrong password, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("no credential at all is still refused", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 without any credential, got %d: %s", rec.Code, rec.Body.String())
		}
	})
}

// TestHandleExportDatabase_StepUpSharesLoginLockout pins that the backup
// step-up, which verifies the same dashboard password as /api/auth/login, is
// bounded by that route's per-client lockout. Without it the password can be
// guessed without limit on a route whose success exports the whole database.
func TestHandleExportDatabase_StepUpSharesLoginLockout(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	t.Cleanup(auth.ResetLoginLimiter)

	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)
	storePassword(t, repo, "correct-horse")

	probe := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	ip := auth.LoginClientIP(probe)

	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
		req.Header.Set(passwordHeader, "wrong-guess")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d: %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if locked, _ := auth.LoginLocked(ip); !locked {
		t.Fatalf("five wrong step-up guesses did not lock the client bucket")
	}

	// While locked, even the right password must not authorize.
	req := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	req.Header.Set(passwordHeader, "correct-horse")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("the correct password was accepted while the client bucket was locked")
	}
}

// TestHandleExportDatabase_NoStore pins that the credential-bearing backup is
// never cacheable: without an explicit directive a shared cache may store the
// 200 response and replay the whole database to a different caller.
func TestHandleExportDatabase_NoStore(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)
	storePassword(t, repo, "correct-horse")
	req := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	req.Header.Set(passwordHeader, "correct-horse")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("export expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("Cache-Control = %q, want no-store on a credential-bearing export", cc)
	}
}
