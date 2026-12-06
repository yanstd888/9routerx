// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestHandleProxyTest_RejectsPrivateURLs pins the D2-FA-1 SSRF fix: the
// proxy-test handler must refuse to dial loopback, RFC1918, link-local, or
// cloud-metadata addresses via the testURL field. Without this guard an
// authenticated dashboard user can use the gateway as an SSRF pivot to reach
// internal services (cloud metadata at 169.254.169.254, RFC1918 hosts, etc.).
func TestHandleProxyTest_RejectsPrivateURLs(t *testing.T) {
	// Public URL that should be allowed (the handler will try to dial it,
	// which will fail since we don't provide a real proxy, but the point is
	// it should NOT be rejected with 403).
	publicURL := "https://example.com/health"

	// Private/loopback/metadata URLs that must be rejected.
	privateURLs := []string{
		"http://169.254.169.254/latest/meta-data/", // AWS/GCP metadata
		"http://[::1]:8080/admin",                  // IPv6 loopback
		"http://10.0.0.1/internal",                 // RFC1918 10/8
		"http://172.16.0.1/secret",                 // RFC1918 172.16/12
		"http://192.168.1.1/router",                // RFC1918 192.168/16
		"http://127.0.0.1:9090/debug",              // loopback
		"http://100.64.0.1/api",                    // CGNAT 100.64/10
		"http://[fe80::1]/link-local",              // link-local IPv6
	}

	for _, privateURL := range privateURLs {
		t.Run(privateURL, func(t *testing.T) {
			// Use a fake proxy URL — the handler should reject the testURL
			// before it even tries to connect through the proxy.
			body := `{"proxyUrl":"http://203.0.113.1:3128","testUrl":"` + privateURL + `"}`
			req := httptest.NewRequest(http.MethodPost, "/api/settings/proxy-test", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			// Create a minimal handler (no repo needed for this test).
			h := &DashboardHandler{}
			h.HandleProxyTest(rec, req)

			if rec.Code != http.StatusForbidden {
				t.Errorf("testURL %q: got status %d, want 403 Forbidden (SSRF blocked)", privateURL, rec.Code)
			}
			respBody := rec.Body.String()
			if !strings.Contains(respBody, "private") && !strings.Contains(respBody, "not allowed") && !strings.Contains(respBody, "blocked") && !strings.Contains(respBody, "forbidden") {
				t.Logf("testURL %q: response body = %q (may not contain expected keywords, but status is correct)", privateURL, respBody)
			}
		})
	}

	// Also test that a public URL is NOT rejected with 403 (it may fail with
	// 500 because there's no real proxy, but it should not be blocked).
	t.Run(publicURL, func(t *testing.T) {
		body := `{"proxyUrl":"http://203.0.113.1:3128","testUrl":"` + publicURL + `"}`
		req := httptest.NewRequest(http.MethodPost, "/api/settings/proxy-test", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		h := &DashboardHandler{}
		h.HandleProxyTest(rec, req)

		if rec.Code == http.StatusForbidden {
			t.Errorf("public URL %q: got 403, want non-403 (public URLs should be allowed)", publicURL)
		}
	})
}
