// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// A poisoned Host header must never steer the authorization code: the derived
// callback falls back to loopback instead of echoing the foreign origin.
func TestCallbackRedirectURIRejectsPoisonedHost(t *testing.T) {
	t.Setenv("TRUSTED_PROXIES", "")
	t.Setenv("TRUST_PROXY", "")
	r := httptest.NewRequest(http.MethodGet, "http://evil.com/api/oauth/authorize", nil)
	r.Host = "evil.com"
	if got := callbackRedirectURI(r); got != "http://localhost:8080/callback" {
		t.Fatalf("callbackRedirectURI = %q, want http://localhost:8080/callback", got)
	}
}

// Same guard when the foreign host arrives through a trusted proxy's
// X-Forwarded-Host rather than the Host header.
func TestCallbackRedirectURIRejectsPoisonedForwardedHost(t *testing.T) {
	t.Setenv("TRUSTED_PROXIES", "10.1.2.3/32")
	t.Setenv("TRUST_PROXY", "")
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/oauth/authorize", nil)
	r.RemoteAddr = "10.1.2.3:4242"
	r.Host = "127.0.0.1"
	r.Header.Set("X-Forwarded-Host", "evil.com")
	if got := callbackRedirectURI(r); got != "http://localhost:8080/callback" {
		t.Fatalf("callbackRedirectURI = %q, want http://localhost:8080/callback", got)
	}
}

// Loopback dashboard hosts are kept, port included.
func TestCallbackRedirectURIKeepsLoopbackHost(t *testing.T) {
	for _, host := range []string{"localhost:20131", "127.0.0.1:20131", "[::1]:20131"} {
		r := httptest.NewRequest(http.MethodGet, "http://"+host+"/api/oauth/authorize", nil)
		r.Host = host
		want := "http://" + host + "/callback"
		if got := callbackRedirectURI(r); got != want {
			t.Errorf("callbackRedirectURI(%q) = %q, want %q", host, got, want)
		}
	}
}

// The configured listen host stays usable (a LAN or named deployment).
func TestCallbackRedirectURIKeepsConfiguredHost(t *testing.T) {
	t.Setenv("HOST", "dashboard.internal")
	t.Setenv("TRUSTED_PROXIES", "")
	t.Setenv("TRUST_PROXY", "")
	r := httptest.NewRequest(http.MethodGet, "http://dashboard.internal:20131/api/oauth/authorize", nil)
	r.Host = "dashboard.internal:20131"
	if got := callbackRedirectURI(r); got != "http://dashboard.internal:20131/callback" {
		t.Fatalf("callbackRedirectURI = %q, want http://dashboard.internal:20131/callback", got)
	}
}

// The settings-backed tunnel hostname (tailscaleUrl) is trusted by the
// dashboard login guard, so the OAuth callback must trust the same exact host.
func TestCallbackRedirectURIKeepsSettingsTunnelHost(t *testing.T) {
	t.Setenv("HOST", "")
	t.Setenv("TRUSTED_PROXIES", "")
	t.Setenv("TRUST_PROXY", "")
	r := httptest.NewRequest(http.MethodGet, "http://ts.example.com:20131/api/oauth/authorize", nil)
	r.Host = "ts.example.com:20131"
	raw := map[string]any{"tailscaleUrl": "https://ts.example.com"}
	if got := callbackRedirectURI(r, raw); got != "http://ts.example.com:20131/callback" {
		t.Fatalf("callbackRedirectURI = %q, want http://ts.example.com:20131/callback", got)
	}
}

// Fail-closed tunnel detection must not turn into an allow-any-host rule for
// the callback: an unknown DNS name stays rejected even when a tunnel is on.
func TestCallbackRedirectURIRejectsUnknownHostWithTunnelEnabled(t *testing.T) {
	t.Setenv("HOST", "")
	t.Setenv("TRUSTED_PROXIES", "")
	t.Setenv("TRUST_PROXY", "")
	r := httptest.NewRequest(http.MethodGet, "http://attacker.example/api/oauth/authorize", nil)
	r.Host = "attacker.example"
	raw := map[string]any{"tunnelEnabled": true, "tailscaleEnabled": true}
	if got := callbackRedirectURI(r, raw); got != "http://localhost:8080/callback" {
		t.Fatalf("callbackRedirectURI = %q, want http://localhost:8080/callback", got)
	}
}

// The exchange fallback must apply the same host validation as authorize: an
// unvalidated request host must not steer the code exchange.
func TestExchangeRedirectURIRejectsPoisonedHost(t *testing.T) {
	t.Setenv("TRUSTED_PROXIES", "")
	t.Setenv("TRUST_PROXY", "")
	r := httptest.NewRequest(http.MethodPost, "http://evil.com/api/oauth/exchange", nil)
	r.Host = "evil.com"
	if got := exchangeRedirectURI(r, "", ""); got != "http://localhost:8080/callback" {
		t.Fatalf("exchangeRedirectURI = %q, want http://localhost:8080/callback", got)
	}
}

// An allowlisted explicit redirect_uri still wins over the derived value.
func TestCallbackRedirectURIExplicitWins(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://evil.com/api/oauth/authorize?redirect_uri="+
		"http%3A%2F%2Flocalhost%3A20131%2Fcallback", nil)
	r.Host = "evil.com"
	if got := callbackRedirectURI(r); got != "http://localhost:20131/callback" {
		t.Fatalf("callbackRedirectURI = %q, want explicit http://localhost:20131/callback", got)
	}
}
