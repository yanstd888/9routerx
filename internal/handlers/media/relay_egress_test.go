// 9RouterX — source port and modifications by https://github.com/yanstd888/ — https://t.me/aiclub_id
package media

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	internalproxy "github.com/yanstd888/9routerx/internal/proxy"
)

// deadProxyTransport fails every request, the way a dead relay or pool member
// does.
type deadProxyTransport struct{ err error }

func (t deadProxyTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, t.err }

// TestDoDirectOrClientRefusesDirectEgressForAssignedProxy pins the fail-closed
// rule: when the operator assigned a proxy, a transport failure must surface,
// not be retried over the host's real IP.
func TestDoDirectOrClientRefusesDirectEgressForAssignedProxy(t *testing.T) {
	var directHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	old := directHTTPClient
	directHTTPClient = srv.Client()
	defer func() { directHTTPClient = old }()

	req := httptest.NewRequest(http.MethodGet, srv.URL, nil)
	req.RequestURI = ""
	proxyErr := errors.New("proxy down")
	assigned := internalproxy.ForbidDirectReplay(&http.Client{Transport: deadProxyTransport{err: proxyErr}})
	_, err := doDirectOrClient(t.Context(), assigned, req)
	if err == nil {
		t.Fatal("expected an error, got a direct response")
	}
	if !errors.Is(err, internalproxy.ErrStrictProxyRequired) {
		t.Errorf("error %v does not wrap ErrStrictProxyRequired", err)
	}
	if !errors.Is(err, proxyErr) {
		t.Errorf("error %v lost the transport cause", err)
	}
	if got := directHits.Load(); got != 0 {
		t.Errorf("direct client received %d request(s), want 0", got)
	}
}

// TestDirectReplayErrorLogsAndAllowsUnassignedFallback keeps the other half of
// the policy: an ambient proxy failure may still fall back direct, and the
// fallback is reported rather than silent.
func TestDirectReplayErrorLogsAndAllowsUnassignedFallback(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://provider.internal/v1/models", nil)
	client := &http.Client{Transport: http.DefaultTransport}
	if err := directReplayError(client, req, errors.New("ambient proxy down")); err != nil {
		t.Fatalf("expected fallback to be allowed, got %v", err)
	}
	if err := directReplayError(nil, req, errors.New("no client")); err != nil {
		t.Fatalf("expected nil client to fall back, got %v", err)
	}
}

// TestForwardableUpstreamHeader pins the allowlist: caller credentials and
// gateway routing state never reach the provider, only what it needs to parse
// the request and negotiate the response.
func TestForwardableUpstreamHeader(t *testing.T) {
	tests := map[string]bool{
		"Content-Type":             true,
		"content-type":             true,
		"Accept":                   true,
		"ACCEPT":                   true,
		"Authorization":            false,
		"Cookie":                   false,
		"X-Api-Key":                false,
		"X-Connection-Id":          false,
		"X-Provider-Connection-Id": false,
		"X-Relay-Target":           false,
		"Host":                     false,
	}
	for name, want := range tests {
		if got := forwardableUpstreamHeader(name); got != want {
			t.Errorf("forwardableUpstreamHeader(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestNetlifyRelayRejectsRequestWithoutSecret runs the deployed relay source in
// node and pins the 401 gate plus the target allowlist: without the shared
// secret nothing is dialed, and a correct secret still cannot reach a host
// outside the configured allowlist.
func TestNetlifyRelayRejectsRequestWithoutSecret(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "relay.js")
	if err := os.WriteFile(script, []byte(relayScript(netlifyRelayCode, "s3cret", []string{"allowed.example"})), 0o600); err != nil {
		t.Fatal(err)
	}
	harness := filepath.Join(dir, "harness.js")
	const code = `
const { handler } = require(process.argv[2]);
let fetched = false;
global.fetch = async () => { fetched = true; throw new Error("fetch must not run"); };
(async () => {
  const missing = await handler({ headers: {}, httpMethod: "GET" });
  const wrong = await handler({ headers: { "x-relay-secret": "nope", "x-relay-target": "http://allowed.example" }, httpMethod: "GET" });
  const disallowed = await handler({ headers: { "x-relay-secret": "s3cret", "x-relay-target": "http://provider.internal" }, httpMethod: "GET" });
  const out = { missing: missing.statusCode, wrong: wrong.statusCode, disallowed: disallowed.statusCode, fetched };
  if (out.missing !== 401 || out.wrong !== 401 || out.disallowed !== 403 || out.fetched) {
    console.error(JSON.stringify(out));
    process.exit(1);
  }
})();
`
	if err := os.WriteFile(harness, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, harness, script).CombinedOutput(); err != nil {
		t.Fatalf("relay gate failed: %v: %s", err, out)
	}
}
