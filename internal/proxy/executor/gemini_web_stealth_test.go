// 9RouterX — derived from the work of https://github.com/yanstd888/ — port and modifications by the maintainers — https://t.me/aiclub_id
package executor

import (
	"net/url"
	"testing"

	tls_client "github.com/bogdanfinn/tls-client"
)

// TestGeminiWebSharesTheSessionOnlyWithGoogleHostsOverHTTPS pins the cookie
// copy's destination rule.
//
// The upload URL is named by the server, so the SSRF check alone lets any
// public host through: a compromised upstream could point it at its own host
// and receive the Google session's cookies, over plain http if it liked. The
// copy therefore stays inside Google and on https.
func TestGeminiWebSharesTheSessionOnlyWithGoogleHostsOverHTTPS(t *testing.T) {
	const origin = "https://gemini.google.com"
	const credential = "SID=sid-value; SAPISID=sapisid-value; __Secure-1PSID=psid-value"
	cases := []struct {
		name   string
		target string
		want   bool
	}{
		{"plain http", "http://example.com/upload", false},
		{"foreign https host", "https://evil.example/upload", false},
		{"cleartext google host", "http://content-push.googleapis.com/upload", false},
		{"lookalike host", "https://evilgoogle.com/upload", false},
		{"allowed suffix on a foreign host", "https://google.com.evil.example/upload", false},
		{"content-push service", "https://content-push.googleapis.com/upload", true},
		{"rotation endpoint", "https://accounts.google.com/RotateCookies", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stack, err := newGeminiWebStealthClient(nil, origin, credential, tls_client.NewCookieJar())
			if err != nil {
				t.Fatalf("newGeminiWebStealthClient() error = %v", err)
			}
			stack.shareCredentialTo(tc.target)
			target, err := url.Parse(tc.target)
			if err != nil {
				t.Fatalf("url.Parse(%q) error = %v", tc.target, err)
			}
			carried := false
			for _, cookie := range stack.client.GetCookies(target) {
				if cookie.Name == "SAPISID" {
					carried = true
				}
			}
			if carried != tc.want {
				t.Errorf("shareCredentialTo(%q) carried the session = %v, want %v", tc.target, carried, tc.want)
			}
		})
	}
}
