// 9RouterX — test file for owner-approved SSRF remediation.
package proxypool_daemon

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestNetDialerRefusesPrivateAddressWithoutOptIn pins the connect-time guard:
// a feed entry naming a loopback address must not be TCP-dialed.
func TestNetDialerRefusesPrivateAddressWithoutOptIn(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no local listener: %v", err)
	}
	defer ln.Close()
	if (NetDialer{}).Dial(context.Background(), ln.Addr().String(), time.Second) {
		t.Error("loopback address was dialed without the operator opt-in")
	}
}

// TestHTTPFetcherRefusesInternalRedirect pins the redirect policy: a feed
// answering 30x must not steer the fetch to an internal address.
func TestHTTPFetcherRefusesInternalRedirect(t *testing.T) {
	// The mock feed host is loopback; the fetch guard only permits that under
	// the operator opt-in.
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "true")
	var internalHits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		internalHits.Add(1)
		w.Write([]byte("1.2.3.4:8080\n"))
	}))
	defer internal.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL+"/list.txt", http.StatusFound)
	}))
	defer redirector.Close()
	if _, err := (HTTPFetcher{}).Fetch(context.Background(), redirector.URL, 1024); err == nil {
		t.Error("expected the redirect to be refused")
	}
	if n := internalHits.Load(); n != 0 {
		t.Errorf("redirect target was fetched %d time(s)", n)
	}
}

// TestDualProberRefusesPrivateProxyWithoutOptIn pins the guard on the probe:
// a feed entry naming a loopback proxy must not be connected to.
func TestDualProberRefusesPrivateProxyWithoutOptIn(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxySrv.Close()
	p := DualProber{PrimaryURL: "http://example.com/", SecondaryURL: "http://example.com/"}
	if p.Probe(context.Background(), proxySrv.URL) {
		t.Error("loopback proxy was probed without the operator opt-in")
	}
}
