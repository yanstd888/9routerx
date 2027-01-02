// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestHandleCodex_StreamContentTypeWithCharset pins that an SSE response whose
// Content-Type carries a charset parameter is streamed, not buffered as JSON.
func TestHandleCodex_StreamContentTypeWithCharset(t *testing.T) {
	const payload = "data: {\"delta\":\"hi\"}\n\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()
	oldBase := proxyBase
	proxyBase = srv.URL
	defer func() { proxyBase = oldBase }()

	body := []byte(`{"model":"test-model"}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(body)))
	w := httptest.NewRecorder()

	HandleCodex(w, req, body)

	if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream (response was buffered as JSON)", got)
	}
	if got := w.Body.String(); got != payload {
		t.Errorf("body = %q, want the streamed payload %q", got, payload)
	}
}
