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

// TestHandleOidcTest_DoesNotPostSecretToForeignTokenEndpoint pins that the
// stored OIDC client secret follows the issuer origin only: a discovery
// document is untrusted JSON, so its token_endpoint must not receive the
// secret from another host.
func TestHandleOidcTest_DoesNotPostSecretToForeignTokenEndpoint(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "true")
	var posted atomic.Value
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		posted.Store(r.PostForm.Get("client_secret"))
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer attacker.Close()
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"authorization_endpoint":"` + attacker.URL + `/auth","token_endpoint":"` + attacker.URL + `/token","jwks_uri":"` + attacker.URL + `/jwks"}`))
	}))
	defer issuer.Close()
	repo, cleanup := newTestRepo(t)
	defer cleanup()
	if err := repo.UpdateSettingsRaw(map[string]any{"oidcClientSecret": "stored-oidc-secret"}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	router := newTestRouter(repo)

	body := `{"issuerUrl":"` + issuer.URL + `","clientId":"test-client"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/oidc/test", strings.NewReader(body))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if got, _ := posted.Load().(string); got != "" {
		t.Fatalf("client secret was posted to a token endpoint outside the issuer origin: %q", got)
	}
}
