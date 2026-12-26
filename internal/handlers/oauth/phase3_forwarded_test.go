// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package oauth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// A direct client must not be able to steer the OAuth callback host with
// X-Forwarded-Host: only a trusted proxy's header is honored.
func TestPhase3RequestHostIgnoresSpoofedForwardedHost(t *testing.T) {
	t.Setenv("TRUSTED_PROXIES", "")
	t.Setenv("TRUST_PROXY", "")
	r := httptest.NewRequest(http.MethodGet, "http://good.example/api/oauth/callback", nil)
	r.RemoteAddr = "203.0.113.9:4242" // public peer, not a trusted proxy
	r.Host = "good.example"
	r.Header.Set("X-Forwarded-Host", "evil.example")
	if got := requestHost(r); got != "good.example" {
		t.Fatalf("requestHost = %q, want good.example", got)
	}
	r.Header.Set("X-Forwarded-Proto", "https")
	if got := requestScheme(r); got != "http" {
		t.Fatalf("requestScheme = %q, want http", got)
	}
}

// Behind a trusted proxy the last hop wins; the first entry is client-supplied.
func TestPhase3RequestHostTakesLastForwardedHopFromTrustedProxy(t *testing.T) {
	t.Setenv("TRUSTED_PROXIES", "10.1.2.3/32")
	t.Setenv("TRUST_PROXY", "")
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/oauth/callback", nil)
	r.RemoteAddr = "10.1.2.3:4242" // the configured trusted proxy
	r.Host = "127.0.0.1"
	// Two header fields: a proxy may append its own line instead of joining.
	r.Header["X-Forwarded-Host"] = []string{"evil.example", "mid.example, real.example"}
	r.Header["X-Forwarded-Proto"] = []string{"http", "http, https"}
	if got := requestHost(r); got != "real.example" {
		t.Fatalf("requestHost = %q, want real.example", got)
	}
	if got := requestScheme(r); got != "https" {
		t.Fatalf("requestScheme = %q, want https", got)
	}
}
