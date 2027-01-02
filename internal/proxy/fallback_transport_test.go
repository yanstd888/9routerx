// 9RouterX — all source code port and modification by https://github.com/yanstd888/ — https://t.me/aiclub_id
package proxy

import (
	"net/http"
	"testing"
)

// The Direct leg exists to escape a proxy that refused the tunnel, so it must
// never consult the ambient environment: if it did, a dead HTTPS_PROXY would
// fail the fallback too and the request would have no direct path at all.
func TestDefaultDirectIgnoresEnvironmentProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "http://127.0.0.1:1")

	rt := defaultDirect()
	tr, ok := rt.(*http.Transport)
	if !ok {
		t.Fatalf("defaultDirect() = %T, want *http.Transport", rt)
	}
	if tr.Proxy != nil {
		t.Fatal("the direct fallback must not consult HTTP_PROXY/HTTPS_PROXY/ALL_PROXY")
	}
}
