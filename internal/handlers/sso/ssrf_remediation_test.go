// 9RouterX — test file for owner-approved SSRF remediation.
package sso

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestHandleOidcTest_RefusesInternalIssuer pins the SSRF guard on the
// caller-supplied issuerUrl: discovery must not be fetched from a
// loopback/LAN address.
func TestHandleOidcTest_RefusesInternalIssuer(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Write([]byte(`{"authorization_endpoint":"http://x/auth","token_endpoint":"http://x/token","jwks_uri":"http://x/jwks"}`))
	}))
	defer srv.Close()
	repo, cleanup := newTestRepo(t)
	defer cleanup()
	router := newTestRouter(repo)
	body := `{"issuerUrl":"` + srv.URL + `","clientId":"test-client"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/oidc/test", strings.NewReader(body))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for an internal issuer, got %d: %s", rec.Code, rec.Body.String())
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("internal issuer was fetched %d time(s)", n)
	}
}
