// 9RouterX — test file for owner-approved SSRF remediation.
package tunnel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// TestProbePathRefusesCrossHostRedirect pins the redirect policy of the health
// probe: the peer answering the probed URL must not be able to steer the GET to
// another host (loopback/LAN included).
func TestProbePathRefusesCrossHostRedirect(t *testing.T) {
	var internalHits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		internalHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer internal.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL+r.URL.Path, http.StatusFound)
	}))
	defer redirector.Close()
	if probePath(context.Background(), redirector.URL, "/health") {
		t.Error("cross-host redirect was followed")
	}
	if n := internalHits.Load(); n != 0 {
		t.Errorf("redirect target was fetched %d time(s)", n)
	}
}
