// 9RouterX — test file for owner-approved SSRF remediation.
package webhooks

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// TestWebhookDialGuardRefusesReboundPrivateAddress pins the connect-time check:
// even when the pre-dial guard was fooled by a public DNS answer (the
// rebinding window), the dial itself must refuse a private address.
func TestWebhookDialGuardRefusesReboundPrivateAddress(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	// What a rebinding hostname looks like to the pre-dial guard: public.
	t.Cleanup(setAssertPublicURL(func(string) error { return nil }))
	if err := postMessage(srv.URL, map[string]string{"ping": "pong"}); err == nil {
		t.Error("expected the dial to a rebound private address to be refused")
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("rebound target was dialed %d time(s)", n)
	}
}
