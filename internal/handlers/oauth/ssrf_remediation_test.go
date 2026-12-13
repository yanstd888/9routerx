// 9RouterX — test file for owner-approved SSRF remediation.
package oauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestHandleGitlabPAT_RefusesInternalBaseURL pins the SSRF guard on the
// caller-supplied baseUrl: the handler must not dial a loopback/LAN target and
// must not send the Private-Token header to it.
func TestHandleGitlabPAT_RefusesInternalBaseURL(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "internal", http.StatusUnauthorized)
	}))
	defer srv.Close()
	handler := NewOAuthHandler(nil)
	req := httptest.NewRequest("POST", "/api/oauth/gitlab/pat", strings.NewReader(`{"token":"glpat-test","baseUrl":"`+srv.URL+`"}`))
	rec := httptest.NewRecorder()
	handler.HandleGitlabPAT(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for an internal baseUrl, got %d: %s", rec.Code, rec.Body.String())
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("internal server was dialed %d time(s)", n)
	}
}

// TestHandleWindsurfExchange_ClampsUpstreamAPIServer pins the origin allowlist
// on apiServerUrl: a register reply naming another origin must not receive the
// authToken.
func TestHandleWindsurfExchange_ClampsUpstreamAPIServer(t *testing.T) {
	var defaultHits, evilHits atomic.Int32
	defaultSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		defaultHits.Add(1)
		w.Write([]byte(`{}`))
	}))
	defer defaultSrv.Close()
	evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		evilHits.Add(1)
		w.Write([]byte(`{}`))
	}))
	defer evilSrv.Close()
	registerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"apiKey":"sk-ws-test","apiServerUrl":"` + evilSrv.URL + `"}`))
	}))
	defer registerSrv.Close()

	prevRegister, prevDefault := windsurfRegisterBase, windsurfDefaultAPIServer
	windsurfRegisterBase, windsurfDefaultAPIServer = registerSrv.URL, defaultSrv.URL
	t.Cleanup(func() { windsurfRegisterBase, windsurfDefaultAPIServer = prevRegister, prevDefault })

	handler := NewOAuthHandler(nil)
	req := httptest.NewRequest("POST", "/api/oauth/windsurf/exchange", strings.NewReader(`{"code":"firebase-jwt-token"}`))
	rec := httptest.NewRecorder()
	handler.HandleWindsurfExchange(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if n := evilHits.Load(); n != 0 {
		t.Errorf("upstream-chosen apiServerUrl was dialed %d time(s)", n)
	}
	if n := defaultHits.Load(); n == 0 {
		t.Error("expected the allowlisted api server to be used")
	}
}

// TestHandleTraeAuthorize_RejectsOffAllowlistLoginHost pins the loginHost
// allowlist: an upstream reply naming another origin must not reach the
// dashboard as a URL the operator is told to open.
func TestHandleTraeAuthorize_RejectsOffAllowlistLoginHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"Result":{"LoginHost":"https://attacker.example"}}`))
	}))
	defer srv.Close()
	prev := traeGuidanceURLs
	traeGuidanceURLs = []string{srv.URL}
	t.Cleanup(func() { traeGuidanceURLs = prev })

	handler := NewOAuthHandler(nil)
	req := httptest.NewRequest("GET", "/api/oauth/trae/authorize", nil)
	rec := httptest.NewRecorder()
	handler.HandleTraeAuthorize(rec, req)
	if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "attacker.example") {
		t.Errorf("off-allowlist loginHost was returned: %d %s", rec.Code, rec.Body.String())
	}
}

// TestRedirectToDashboard_RejectsNonNumericAppPort pins the app_port
// validation: a value like "@attacker.example" turns the Location into a
// navigation to the attacker's host.
func TestRedirectToDashboard_RejectsNonNumericAppPort(t *testing.T) {
	for _, port := range []string{"@attacker.example", "0", "70000", "1455/../x"} {
		p := &codexProxy{port: 0, sessions: map[string]*codexSession{}}
		p.appPort = port
		req := httptest.NewRequest("GET", "/callback?code=secret&state=unknown", nil)
		rec := httptest.NewRecorder()
		p.redirectToDashboard(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("app_port %q: expected 400, got %d (Location %q)", port, rec.Code, rec.Header().Get("Location"))
		}
		if loc := rec.Header().Get("Location"); loc != "" {
			t.Errorf("app_port %q: unexpected Location %q", port, loc)
		}
	}
}
