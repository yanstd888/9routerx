// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import (
	"net/http"
	"testing"
)

// TestRouterClientHasNoWholeBodyTimeout pins that streaming responses are not
// killed by a client-wide timeout: http.Client.Timeout covers the whole body
// read, so a long SSE reply would be cut even while the caller's context is
// still live.
func TestRouterClientHasNoWholeBodyTimeout(t *testing.T) {
	if routerClient.Timeout != 0 {
		t.Errorf("routerClient.Timeout = %v, want 0 (request context bounds the call)", routerClient.Timeout)
	}
	transport, ok := routerClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("routerClient.Transport = %T, want *http.Transport", routerClient.Transport)
	}
	if transport.ResponseHeaderTimeout <= 0 {
		t.Error("ResponseHeaderTimeout is unset: a silent upstream would hang forever")
	}
	if transport.IdleConnTimeout <= 0 {
		t.Error("IdleConnTimeout is unset: idle connections would never be reclaimed")
	}
}
