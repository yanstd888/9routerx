// 9RouterX — test file for owner-approved SSRF remediation.
package updater

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestPerformSelfUpdate_RefusesDownloadRedirectToInternal pins the per-hop
// check on the download URL: a redirect from the configured mirror must not
// reach an internal address.
func TestPerformSelfUpdate_RefusesDownloadRedirectToInternal(t *testing.T) {
	// The operator's opt-in covers the configured (first-hop) mirror.
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "true")
	var internalHits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		internalHits.Add(1)
		http.Error(w, "internal", http.StatusInternalServerError)
	}))
	defer internal.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL+"/asset", http.StatusFound)
	}))
	defer redirector.Close()
	stubRunningBinary(t, []byte("ORIGINAL_RUNNING_BINARY"))
	if err := PerformSelfUpdate(redirector.URL+"/asset", strings.Repeat("ff", 32)); err == nil {
		t.Fatal("expected the redirect to be refused")
	}
	if n := internalHits.Load(); n != 0 {
		t.Errorf("redirect target was dialed %d time(s)", n)
	}
}

// TestFetchChecksumManifest_RefusesInternalURL pins the guard on the checksum
// asset URL, which comes from the release payload with no scheme or host check.
func TestFetchChecksumManifest_RefusesInternalURL(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Write([]byte("deadbeef  asset\n"))
	}))
	defer srv.Close()
	if _, err := fetchChecksumManifest(context.Background(), srv.URL+"/"+checksumsAssetName); err == nil {
		t.Fatal("expected an internal checksum URL to be refused")
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("internal checksum host was dialed %d time(s)", n)
	}
}
