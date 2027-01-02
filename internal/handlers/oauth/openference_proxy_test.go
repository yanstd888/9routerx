// 9RouterX — port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestOpenferenceUsesFixedRedirect(t *testing.T) {
	h := NewOAuthHandler(nil)
	rec := httptest.NewRecorder()
	h.HandlePKCEAuthorize(rec, httptest.NewRequest(http.MethodGet, "/api/oauth/pkce/authorize?provider=openference&redirect_uri=http://example.com/callback", nil))
	var response map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response["redirectUri"] != openferenceRedirectURI || !strings.Contains(response["authUrl"], "56123") {
		t.Fatalf("fixed redirect lost: %s", rec.Body.String())
	}
}

func TestOpenferenceLoopbackCompletesOwnProvider(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("client_id") != "omniroute" || r.Form.Get("code_verifier") != "fixture-verifier" || r.Form.Get("redirect_uri") != openferenceRedirectURI {
			t.Errorf("Openference grant mixed with another provider: %v", r.Form)
		}
		_, _ = w.Write([]byte(`{"access_token":"fixture-access","refresh_token":"fixture-refresh","expires_in":3600}`))
	}))
	defer mock.Close()
	old := pkceProviders["openference"]
	cfg := *old
	cfg.tokenURL = mock.URL
	pkceProviders["openference"] = &cfg
	oldLoopback := openferenceLoopback
	openferenceLoopback = &codexProxy{port: 0, sessions: map[string]*codexSession{}}
	t.Cleanup(func() {
		openferenceLoopback.stop()
		openferenceLoopback = oldLoopback
		pkceProviders["openference"] = old
	})
	h := NewOAuthHandler(nil)
	rememberIssuedPKCE("fixture-state", "fixture-verifier")
	rec := httptest.NewRecorder()
	h.HandleOpenferenceStartProxy(rec, httptest.NewRequest(http.MethodGet, "/api/oauth/openference/start-proxy?app_port=20128&state=fixture-state&code_verifier=fixture-verifier&redirect_uri="+openferenceRedirectURI, nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"success":true`) {
		t.Fatalf("listener did not start: %s", rec.Body.String())
	}
	callback := httptest.NewRecorder()
	openferenceLoopback.ServeHTTP(callback, httptest.NewRequest(http.MethodGet, "/callback?state=fixture-state&code=fixture-code", nil))
	poll := httptest.NewRecorder()
	h.HandleOpenferencePollStatus(poll, httptest.NewRequest(http.MethodGet, "/api/oauth/openference/poll-status?state=fixture-state", nil))
	if !strings.Contains(poll.Body.String(), `"status":"done"`) || !strings.Contains(poll.Body.String(), `"connectionId":"of-`) {
		t.Fatalf("wrong exchange outcome: %s", poll.Body.String())
	}
}

// swapOpenferenceLoopback points the shared proxy at an ephemeral port for one
// test and restores it afterwards.
func swapOpenferenceLoopback(t *testing.T) {
	t.Helper()
	old := openferenceLoopback
	openferenceLoopback = &codexProxy{port: 0, sessions: map[string]*codexSession{}}
	t.Cleanup(func() {
		openferenceLoopback.stop()
		openferenceLoopback = old
	})
}

// TestOpenferenceStartProxyRejectsUnissuedState pins the state and verifier to
// the values this server minted in HandlePKCEAuthorize. Otherwise a cross-site
// link can register its own pair and plant a login for an account it owns.
func TestOpenferenceStartProxyRejectsUnissuedState(t *testing.T) {
	swapOpenferenceLoopback(t)
	h := NewOAuthHandler(nil)
	q := url.Values{
		"app_port":      {"20128"},
		"state":         {"attacker-state"},
		"code_verifier": {"attacker-verifier"},
		"redirect_uri":  {openferenceRedirectURI},
	}
	rec := httptest.NewRecorder()
	h.HandleOpenferenceStartProxy(rec, httptest.NewRequest(http.MethodGet, "/api/oauth/openference/start-proxy?"+q.Encode(), nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for an unissued state/verifier: %s", rec.Code, rec.Body.String())
	}
}

// TestOpenferenceStartProxyClaimsStateOnce is the single-use half: a minted
// pair starts one login, and replaying it is rejected.
func TestOpenferenceStartProxyClaimsStateOnce(t *testing.T) {
	swapOpenferenceLoopback(t)
	rememberIssuedPKCE("of-single-use", "of-single-use-verifier")
	h := NewOAuthHandler(nil)
	q := url.Values{
		"app_port":      {"20128"},
		"state":         {"of-single-use"},
		"code_verifier": {"of-single-use-verifier"},
		"redirect_uri":  {openferenceRedirectURI},
	}
	first := httptest.NewRecorder()
	h.HandleOpenferenceStartProxy(first, httptest.NewRequest(http.MethodGet, "/api/oauth/openference/start-proxy?"+q.Encode(), nil))
	if first.Code != http.StatusOK || !strings.Contains(first.Body.String(), `"success":true`) {
		t.Fatalf("first start failed: %d %s", first.Code, first.Body.String())
	}
	replay := httptest.NewRecorder()
	h.HandleOpenferenceStartProxy(replay, httptest.NewRequest(http.MethodGet, "/api/oauth/openference/start-proxy?"+q.Encode(), nil))
	if replay.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 on replay: %s", replay.Code, replay.Body.String())
	}
}
